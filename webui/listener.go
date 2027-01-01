package webui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/fromix-de/libgate/cert"
	"github.com/fromix-de/libgate/config"
)

// Listener serves the web interface, on one address of each protocol. Rebind
// moves it to other addresses while the process keeps running.
type Listener struct {
	server          *http.Server
	tls             bool
	shutdownTimeout time.Duration
	logger          *slog.Logger

	mu      sync.Mutex
	current []net.Listener
	retired map[net.Listener]bool
	failed  chan error
}

// NewListener creates the HTTP server of the web interface. certificates is
// nil when it is served over plain HTTP.
func NewListener(cfg config.HTTP, certificates *cert.WebStore, logger *slog.Logger) *Listener {
	server := &http.Server{
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	if certificates != nil {
		server.TLSConfig = certificates.TLSConfig()
	}
	return &Listener{server: server, tls: certificates != nil, shutdownTimeout: cfg.ShutdownTimeout, logger: logger,
		retired: map[net.Listener]bool{}, failed: make(chan error, 1)}
}

// Handle sets what the web interface answers and what ends the open streams
// when it shuts down. It must be called before Run.
func (w *Listener) Handle(handler http.Handler, endStreams func()) {
	w.server.Handler = handler
	w.server.RegisterOnShutdown(endStreams)
}

// Listen opens the first listeners. It runs before the sandbox is applied. An
// address the system no longer has does not keep the other one from working.
func (w *Listener) Listen(listen string) error {
	var errs []error
	for _, address := range config.ListenAddresses(listen) {
		listeners, err := w.open(address)
		if err != nil {
			errs = append(errs, fmt.Errorf("listen: %w", err))
			continue
		}
		w.current = append(w.current, listeners...)
	}
	if len(w.current) == 0 {
		return errors.Join(errs...)
	}
	for _, err := range errs {
		w.logger.Error("web interface not available on one address", "error", err)
	}
	return nil
}

// open opens an address. A port alone stands for all addresses of both
// protocols, each with a socket of its own; a system without IPv6 serves IPv4.
func (w *Listener) open(address string) ([]net.Listener, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if host != "" {
		network := "tcp4"
		if strings.Contains(host, ":") {
			network = "tcp6"
		}
		listener, err := net.Listen(network, address)
		if err != nil {
			return nil, err
		}
		return []net.Listener{listener}, nil
	}
	four, err := net.Listen("tcp4", address)
	if err != nil {
		return nil, err
	}
	six, err := net.Listen("tcp6", net.JoinHostPort("::", port))
	if errors.Is(err, syscall.EADDRINUSE) {
		return nil, errors.Join(err, four.Close())
	}
	if err != nil {
		w.logger.Warn("web interface without IPv6", "error", err)
		return []net.Listener{four}, nil
	}
	return []net.Listener{four, six}, nil
}

// openAll opens all addresses or none. An address that is served already
// keeps its listener.
func (w *Listener) openAll(addresses []string) (list []net.Listener, err error) {
	var opened []net.Listener
	for _, address := range addresses {
		if i := slices.IndexFunc(w.current, func(l net.Listener) bool { return l.Addr().String() == address }); i >= 0 {
			list = append(list, w.current[i])
			continue
		}
		listeners, err := w.open(address)
		if err != nil {
			for _, l := range opened {
				err = errors.Join(err, l.Close())
			}
			return nil, err
		}
		opened = append(opened, listeners...)
		list = append(list, listeners...)
	}
	return list, nil
}

// Run serves until ctx is cancelled or a listener fails.
func (w *Listener) Run(ctx context.Context) error {
	w.mu.Lock()
	for _, listener := range w.current {
		go w.serve(listener)
	}
	w.mu.Unlock()
	select {
	case err := <-w.failed:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), w.shutdownTimeout)
	defer cancel()
	if err := w.server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}

// Rebind moves the web interface to listen. The new addresses are opened
// first; open connections on the old ones are kept until they end. When the
// port stays the same and an address conflicts with an old listener, the old
// ones are closed first and reopened if the new addresses fail.
func (w *Listener) Rebind(listen string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	addresses := config.ListenAddresses(listen)
	next, err := w.openAll(addresses)
	if errors.Is(err, syscall.EADDRINUSE) && w.samePort(listen) {
		var old []string
		for _, listener := range w.current {
			old = append(old, listener.Addr().String())
			w.retire(listener)
		}
		w.current = nil
		if next, err = w.openAll(addresses); err != nil {
			return errors.Join(err, w.reopen(old))
		}
	} else if err != nil {
		return err
	}
	w.use(next)
	return nil
}

// use serves the listeners of next and retires the others.
func (w *Listener) use(next []net.Listener) {
	for _, listener := range w.current {
		if !slices.Contains(next, listener) {
			w.retire(listener)
		}
	}
	for _, listener := range next {
		if !slices.Contains(w.current, listener) {
			go w.serve(listener)
			w.logger.Info("web interface listening", "address", listener.Addr().String())
		}
	}
	w.current = next
}

// retire closes listener; its Serve call ends without an error.
func (w *Listener) retire(listener net.Listener) {
	w.retired[listener] = true
	if err := listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		w.logger.Warn("closing web listener failed", "error", err)
	}
}

// reopen restores the previous listeners after a failed rebind.
func (w *Listener) reopen(addresses []string) error {
	list, err := w.openAll(addresses)
	if err != nil {
		err = fmt.Errorf("reopen %s: %w", strings.Join(addresses, ", "), err)
		w.fail(err)
		return err
	}
	w.use(list)
	return nil
}

func (w *Listener) serve(listener net.Listener) {
	var err error
	if w.tls {
		err = w.server.ServeTLS(listener, "", "")
	} else {
		err = w.server.Serve(listener)
	}
	if errors.Is(err, http.ErrServerClosed) {
		return
	}
	w.mu.Lock()
	retired := w.retired[listener]
	delete(w.retired, listener)
	w.mu.Unlock()
	if retired {
		return
	}
	w.fail(fmt.Errorf("serve: %w", err))
}

func (w *Listener) fail(err error) {
	select {
	case w.failed <- err:
	default:
	}
}

// samePort reports whether listen uses the port served now.
func (w *Listener) samePort(listen string) bool {
	return slices.ContainsFunc(w.current, func(l net.Listener) bool {
		tcp, ok := l.Addr().(*net.TCPAddr)
		return ok && config.ListenPort(listen) == strconv.Itoa(tcp.Port)
	})
}
