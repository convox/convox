package stdapi

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
)

type Response struct {
	http.ResponseWriter
	code int
	sent bool
}

func (r *Response) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("hijack not supported for %T", r.ResponseWriter)
	}
	return h.Hijack()
}

func (r *Response) Code() int {
	return r.code
}

func (r *Response) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		r.sent = true
		f.Flush()
	}
}

func (r *Response) Write(data []byte) (int, error) {
	r.sent = true
	return r.ResponseWriter.Write(data)
}

func (r *Response) WriteHeader(code int) {
	r.code = code
	r.ResponseWriter.WriteHeader(code)
}
