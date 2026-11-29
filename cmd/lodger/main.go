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
	"github.com/stijnie2210/lodger/internal/incus"
	"github.com/stijnie2210/lodger/internal/opennebula"
	"github.com/stijnie2210/lodger/internal/server"
	"github.com/stijnie2210/lodger/web"
)

var version = "dev"

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error(err.Error())
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	addr := flag.String("addr", "127.0.0.1:7878", "address to listen on")
	var o engineOptions
	flag.BoolVar(&o.demo, "demo", false, "use the built-in demo engine instead of a real cloud")
	flag.StringVar(&o.kind, "engine", "opennebula", "which cloud: opennebula or incus")
	flag.StringVar(&o.endpoint, "endpoint", "", "API endpoint, e.g. https://cloud.example.net/RPC2 for OpenNebula or https://host:8443 for Incus (required unless -demo)")
	flag.StringVar(&o.authFile, "auth", "", "OpenNebula: file with user:password (default $ONE_AUTH or ~/.one/one_auth)")
	flag.StringVar(&o.project, "project", "", "Incus: the project to work in")
	flag.StringVar(&o.cert, "cert", "", "Incus: client certificate (PEM)")
	flag.StringVar(&o.key, "key", "", "Incus: client key (PEM)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	readOnly := flag.Bool("read-only", false, "only look: refuse to create, stop, start or delete machines and disks")
	flag.StringVar(&o.serverCert, "server-cert", "", "Incus: the server's certificate (PEM), so Lodger knows it talks to the right server")
	flag.Parse()
	if *showVersion {
		fmt.Println("lodger", version)
		return nil
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	engine, err := pickEngine(ctx, log, o)
	if err != nil {
		return err
	}
	if *readOnly {
		engine = cloud.ReadOnly(engine)
		log.Info("read-only: Lodger refuses every change")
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
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	log.Info("Lodger is running", "version", version, "engine", engine.Info(ctx).Name, "url", "http://"+ln.Addr().String())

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

type engineOptions struct {
	demo       bool
	kind       string
	endpoint   string
	authFile   string
	project    string
	cert       string
	key        string
	serverCert string
}

func pickEngine(ctx context.Context, log *slog.Logger, o engineOptions) (cloud.Engine, error) {
	home, _ := os.UserHomeDir()
	if o.demo {
		return demo.New(home, nil), nil
	}
	if o.endpoint == "" {
		return nil, errors.New("tell Lodger which cloud to use with -endpoint, or run it with -demo.\nLodger ignores ONE_XMLRPC on purpose, so it never acts on a cloud you didn't name")
	}
	switch o.kind {
	case "incus":
		engine, err := incus.New(incus.Config{
			Endpoint:       o.endpoint,
			Project:        o.project,
			CertFile:       o.cert,
			KeyFile:        o.key,
			ServerCertFile: o.serverCert,
			Home:           home,
			Log:            log,
		})
		if err != nil {
			return nil, fmt.Errorf("%w\nRun with -demo to try Lodger without a cloud.", err)
		}
		log.Info("connected to Incus", "endpoint", o.endpoint, "project", o.project, "version", engine.Version())
		if info, err := os.Stat(o.key); err == nil && info.Mode().Perm()&0o077 != 0 {
			log.Warn(o.key + " can be read by other users on this computer; run chmod 600 on it")
		}
		return engine, nil
	case "opennebula":
	default:
		return nil, fmt.Errorf("unknown -engine %q: use opennebula or incus", o.kind)
	}
	cfg := opennebula.ConfigFromEnv()
	cfg.Endpoint = o.endpoint
	if o.authFile != "" {
		cfg.AuthFile = o.authFile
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
	for _, w := range engine.Warnings(cfg) {
		log.Warn(w)
	}
	return engine, nil
}
