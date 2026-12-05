package stdapi

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"net"
	"net/http"
	"strings"

	"github.com/gorilla/mux"
	"github.com/gorilla/websocket"
	"github.com/pkg/errors"
)

type HandlerFunc func(c *Context) error

type Middleware func(fn HandlerFunc) HandlerFunc

type Router struct {
	*mux.Router
	Middleware []Middleware
	Parent     *Router
	Server     *Server
}

type Route struct {
	*mux.Route
	Router *Router
}

func (rt *Router) MatcherFunc(fn mux.MatcherFunc) *Router {
	return &Router{
		Parent: rt,
		Router: rt.Router.MatcherFunc(fn).Subrouter(),
		Server: rt.Server,
	}
}

func (rt *Router) HandleNotFound(fn HandlerFunc) {
	rt.Router.NotFoundHandler = rt.http(fn)
}

func (rt *Router) Redirect(method, path string, code int, target string) {
	rt.Handle(path, Redirect(code, target)).Methods(method)
}

func (rt *Router) Route(method, path string, fn HandlerFunc) Route {
	switch method {
	case "SOCKET":
		return Route{
			Route:  rt.Handle(path, rt.websocket(fn)).Methods("GET").Headers("Upgrade", "websocket"),
			Router: rt,
		}
	case "ANY":
		return Route{
			Route:  rt.Handle(path, rt.http(fn)),
			Router: rt,
		}
	default:
		return Route{
			Route:  rt.Handle(path, rt.http(fn)).Methods(method),
			Router: rt,
		}
	}
}

func (rt *Router) Static(path string, files FileSystem) Route {
	prefix := fmt.Sprintf("%s/", path)

	return Route{
		Route:  rt.PathPrefix(prefix).Handler(http.StripPrefix(prefix, http.FileServer(files))),
		Router: rt,
	}
}

func (rt *Router) Subrouter(prefix string, fn func(*Router)) {
	fn(&Router{
		Parent: rt,
		Router: rt.PathPrefix(prefix).Subrouter(),
		Server: rt.Server,
	})
}

func (rt *Router) Use(mw Middleware) {
	rt.Middleware = append(rt.Middleware, mw)
}

func (rt *Router) UseHandlerFunc(fn http.HandlerFunc) {
	rt.Middleware = append(rt.Middleware, func(gn HandlerFunc) HandlerFunc {
		return func(c *Context) error {
			fn(c.response, c.request)
			return gn(c)
		}
	})
}

func (rt *Router) context(name string, w http.ResponseWriter, r *http.Request, conn *websocket.Conn) (*Context, error) {
	id, err := generateId(12)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	w.Header().Add("Request-Id", id)

	c := NewContext(w, r)

	c.context = context.WithValue(r.Context(), "request.id", id)
	c.id = id
	c.logger = rt.Server.Logger.Prepend("id=%s", id).At(name)
	c.name = name
	c.ws = conn

	return c, nil
}

func (rt *Router) handle(fn HandlerFunc, c *Context) error {
	defer func() {
		if rt.Server.Recover == nil {
			return
		}
		err := recover()
		if err == http.ErrAbortHandler || err == nil {
			return
		}

		switch t := err.(type) {
		case error:
			rt.Server.Recover(t, c)
		case string:
			rt.Server.Recover(fmt.Errorf(t), c)
		case fmt.Stringer:
			rt.Server.Recover(fmt.Errorf(t.String()), c)
		default:
			panic(t)
		}
	}()

	c.logger = c.logger.Append("method=%q path=%q", c.request.Method, c.request.URL.Path).Start()

	// rw := &responseWriter{ResponseWriter: c.response, code: 200}
	// c.response = rw

	mw := []Middleware{}

	p := rt.Parent

	for {
		if p == nil {
			break
		}

		mw = append(p.Middleware, mw...)

		p = p.Parent
	}

	mw = append(mw, rt.Middleware...)

	fnmw := rt.wrap(fn, mw...)

	errr := fnmw(c) // non-standard error name to avoid wrapping

	if ne, ok := errr.(*net.OpError); ok {
		c.logger.Logf("state=closed error=%q", ne.Err)
		return nil
	}

	code := c.response.Code()

	if code == 0 && errr != nil && !c.sent() {
		code = http.StatusInternalServerError

		var apiErr Error
		if stderrors.As(errr, &apiErr) {
			code = apiErr.Code()
		}
	}

	if code == 0 {
		code = 200
	}

	c.logger.Logf("response=%d", code)

	return errr
}

func (rt *Router) http(fn HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := rt.context(functionName(fn), w, r, nil)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}

		if err := rt.handle(fn, c); err != nil {
			// errors.As walks the Unwrap chain, so typed errors survive
			// wrapping (e.g. errors.WithStack) that hides the interface
			var apiErr Error
			if stderrors.As(err, &apiErr) {
				c.logger.Append("code=%d", apiErr.Code()).Error(err)
				writeErrorResponse(c.response, c.request, apiErr.Error(), apiErr.Code())
			} else {
				c.logger.Error(err)
				writeErrorResponse(c.response, c.request, err.Error(), http.StatusInternalServerError)
			}
		}
	}
}

var upgrader = websocket.Upgrader{ReadBufferSize: 10 * 1024, WriteBufferSize: 10 * 1024}

func (rt *Router) websocket(fn HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			w.Write([]byte(fmt.Sprintf("ERROR: %s\n", err.Error())))
			return
		}

		var c *Context

		defer func() {
			if c != nil {
				c.drainWebsocket()
			}
		}()

		// empty binary message signals EOF
		defer conn.WriteMessage(websocket.BinaryMessage, []byte{})
		// defer conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(1000, ""))

		c, err = rt.context(functionName(fn), w, r, conn)
		if err != nil {
			conn.WriteMessage(websocket.TextMessage, []byte(fmt.Sprintf("ERROR: %s\n", err.Error())))
			return
		}

		if err := rt.handle(fn, c); err != nil {
			conn.WriteMessage(websocket.TextMessage, []byte(fmt.Sprintf("ERROR: %s\n", err.Error())))
			return
		}
	}
}

func (rt *Router) wrap(fn HandlerFunc, m ...Middleware) HandlerFunc {
	if len(m) == 0 {
		return fn
	}

	return m[0](rt.wrap(fn, m[1:len(m)]...))
}

func acceptsJSON(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept"), ",") {
		mt := strings.TrimSpace(strings.SplitN(part, ";", 2)[0])
		if mt == "application/json" {
			return true
		}
	}
	return false
}

func writeErrorResponse(w http.ResponseWriter, r *http.Request, msg string, code int) {
	if acceptsJSON(r) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(map[string]string{"error": msg})
		return
	}
	http.Error(w, msg, code)
}

// type responseWriter struct {
//   http.ResponseWriter
//   bytes int64
//   code  int
// }

// func (w *responseWriter) Flush() {
//   if f, ok := w.ResponseWriter.(http.Flusher); ok {
//     f.Flush()
//   }
// }

// func (w *responseWriter) Write(data []byte) (int, error) {
//   n, err := w.ResponseWriter.Write(data)
//   w.bytes += int64(n)
//   return n, err
// }

// func (w *responseWriter) WriteHeader(code int) {
//   w.code = code
//   w.ResponseWriter.WriteHeader(code)
// }
