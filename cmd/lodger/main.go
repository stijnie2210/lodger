package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/stijnie2210/lodger/internal/cloud"
	"github.com/stijnie2210/lodger/internal/demo"
	"github.com/stijnie2210/lodger/internal/opennebula"
	"github.com/stijnie2210/lodger/internal/server"
	"github.com/stijnie2210/lodger/web"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error(err.Error())
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	addr := flag.String("addr", "127.0.0.1:7878", "address to listen on")
	useDemo := flag.Bool("demo", false, "use the built-in demo engine instead of a real cloud")
	endpoint := flag.String("endpoint", "", "OpenNebula XML-RPC endpoint, e.g. https://cloud.example.net/RPC2 (required unless -demo)")
	authFile := flag.String("auth", "", "file with user:password for OpenNebula (default $ONE_AUTH or ~/.one/one_auth)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	engine, err := pickEngine(ctx, log, *useDemo, *endpoint, *authFile)
	if err != nil {
		return err
	}

	host, _, err := net.SplitHostPort(*addr)
	if err != nil {
		return fmt.Errorf("invalid -addr %q: %w", *addr, err)
	}
	allowed := []string{"localhost", "127.0.0.1", "::1"}
	if host != "" && host != "0.0.0.0" && host != "::" {
		allowed = append(allowed, host)
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && !ip.IsLoopback() || ip == nil && host != "localhost" {
		log.Warn("Lodger is listening beyond this machine; anyone who can reach it can act with your cloud credentials", "addr", *addr)
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           server.New(engine, web.Assets(), log, allowed),
		ReadHeaderTimeout: 10 * time.Second,
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	log.Info("Lodger is running", "engine", engine.Name(), "url", "http://"+ln.Addr().String())

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
	return nil
}

func pickEngine(ctx context.Context, log *slog.Logger, useDemo bool, endpoint, authFile string) (cloud.Engine, error) {
	if useDemo {
		home, _ := os.UserHomeDir()
		return demo.New(home, nil), nil
	}
	if endpoint == "" {
		return nil, errors.New("tell Lodger which cloud to use with -endpoint, or run it with -demo.\nLodger ignores ONE_XMLRPC on purpose, so it never acts on a cloud you didn't name")
	}
	cfg := opennebula.ConfigFromEnv()
	cfg.Endpoint = endpoint
	if authFile != "" {
		cfg.AuthFile = authFile
	}
	engine, err := opennebula.New(cfg)
	if err != nil {
		return nil, fmt.Errorf("%w\nRun with -demo to try Lodger without a cloud.", err)
	}
	vctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	version, err := engine.Version(vctx)
	if err != nil {
		return nil, fmt.Errorf("can't reach OpenNebula at %s: %w", cfg.Endpoint, err)
	}
	log.Info("connected to OpenNebula", "endpoint", cfg.Endpoint, "version", version)
	return engine, nil
}
