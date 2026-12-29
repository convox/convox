package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/convox/convox/pkg/api"
	"github.com/convox/convox/pkg/common"
)

// terraform/api/k8s sets the router's retry timeout to match these
var (
	shutdownDelay   = 5 * time.Second
	shutdownTimeout = 20 * time.Second
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: %s\n", err)
	}
}

func run() error {
	common.InitializeKlog()

	s, err := api.New()
	if err != nil {
		return err
	}

	s.Password = os.Getenv("PASSWORD")

	if s.Password == "" {
		fmt.Fprintf(os.Stderr, "WARNING: PASSWORD is empty -- password-based API authentication is disabled\n")
	}

	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM)

	return serve(s, ":5443", ch)
}

func serve(s *api.Server, addr string, ch <-chan os.Signal) error {
	done := make(chan struct{})

	go func() {
		defer close(done)
		handleSignals(s, ch)
	}()

	if err := s.Listen("https", addr); !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	<-done

	return nil
}

func handleSignals(s *api.Server, ch <-chan os.Signal) {
	sig := <-ch

	fmt.Printf("ns=rack at=signal signal=%v terminate=true\n", sig)

	if p, ok := s.Provider.(interface{ BeginStop() }); ok {
		p.BeginStop()
	}

	// the router and in-cluster callers send requests here until they see the pod go
	time.Sleep(shutdownDelay)

	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := s.Shutdown(ctx); err != nil {
		fmt.Printf("ns=rack at=shutdown error=%q\n", err)
	}
}
