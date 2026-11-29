package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/stijnie2210/lodger/internal/cloud"
	"github.com/stijnie2210/lodger/internal/demo"
	"github.com/stijnie2210/lodger/internal/incus"
	"github.com/stijnie2210/lodger/internal/opennebula"
	"github.com/stijnie2210/lodger/internal/proxmox"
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
	flag.StringVar(&o.kind, "engine", "opennebula", "which cloud: opennebula, incus or proxmox")
	flag.StringVar(&o.endpoint, "endpoint", "", "API endpoint, e.g. https://cloud.example.net/RPC2 for OpenNebula or https://host:8443 for Incus or https://host:8006 for Proxmox (required unless -demo)")
	flag.StringVar(&o.authFile, "auth", "", "OpenNebula: file with user:password (default $ONE_AUTH or ~/.one/one_auth); Proxmox: file with your API token, user@realm!tokenid=secret")
	flag.StringVar(&o.project, "project", "", "Incus: the project to work in")
	flag.StringVar(&o.pool, "pool", "", "Proxmox: the resource pool to work in")
	flag.StringVar(&o.cert, "cert", "", "Incus: client certificate (PEM)")
	flag.StringVar(&o.key, "key", "", "Incus: client key (PEM)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	tokenFile := flag.String("token-file", "", "file with the token that lets your browser in (default: lodger/token in your user config folder, created if missing)")
	readOnly := flag.Bool("read-only", false, "only look: refuse to create, stop, start or delete machines and disks")
	flag.StringVar(&o.serverCert, "server-cert", "", "the server's certificate (PEM), so Lodger knows it talks to the right server; required for Incus, and for Proxmox when its certificate isn't from a trusted authority")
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
		log.Warn("Lodger is listening beyond this machine; anyone who can reach it and has the token can act with your cloud credentials, over plain http", "addr", *addr)
	}

	token := ""
	if !o.demo {
		token, err = loadToken(*tokenFile)
		if err != nil {
			return err
		}
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           server.New(engine, web.Assets(), log, allowed, token),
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
	link := "http://" + ln.Addr().String() + "/"
	if token != "" {
		link += "#token=" + token
	}
	log.Info("Lodger is running", "version", version, "engine", engine.Info(ctx).Name)
	fmt.Fprintf(os.Stderr, "\n  Open %s\n\n", link)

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

func loadToken(path string) (string, error) {
	if path == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return "", fmt.Errorf("finding a place for the token: %w (use -token-file)", err)
		}
		path = filepath.Join(dir, "lodger", "token")
	}
	if b, err := os.ReadFile(path); err == nil {
		t := strings.TrimSpace(string(b))
		if len(t) < 32 {
			return "", fmt.Errorf("%s holds a token shorter than 32 characters; delete it and Lodger makes a new one", path)
		}
		if cloud.OpenToOthers(path) {
			return "", fmt.Errorf("%s can be read by other users on this computer; run chmod 600 on it", path)
		}
		return t, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("reading the token: %w", err)
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	t := base64.RawURLEncoding.EncodeToString(raw)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", fmt.Errorf("saving the token: %w", err)
	}
	if err := os.WriteFile(path, []byte(t+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("saving the token: %w", err)
	}
	return t, nil
}

type engineOptions struct {
	demo       bool
	kind       string
	endpoint   string
	authFile   string
	project    string
	pool       string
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
		if cloud.OpenToOthers(o.key) {
			log.Warn(o.key + " can be read by other users on this computer; run chmod 600 on it")
		}
		return engine, nil
	case "proxmox":
		engine, err := proxmox.New(ctx, proxmox.Config{
			Endpoint:       o.endpoint,
			TokenFile:      o.authFile,
			ServerCertFile: o.serverCert,
			Pool:           o.pool,
			Home:           home,
			Log:            log,
		})
		if err != nil {
			return nil, fmt.Errorf("%w\nRun with -demo to try Lodger without a cloud.", err)
		}
		log.Info("connected to Proxmox VE", "endpoint", o.endpoint, "pool", o.pool, "version", engine.Version())
		if cloud.OpenToOthers(o.authFile) {
			log.Warn(o.authFile + " can be read by other users on this computer; run chmod 600 on it")
		}
		return engine, nil
	case "opennebula":
	default:
		return nil, fmt.Errorf("unknown -engine %q: use opennebula, incus or proxmox", o.kind)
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
