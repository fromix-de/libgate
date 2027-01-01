package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/fromix-de/libgate/config"
	"github.com/fromix-de/libgate/product"
	"github.com/fromix-de/libgate/store"
)

// Config is the configuration of a product, which embeds config.Base.
type Config interface {
	Common() config.Base
	CheckEnvironment() error
}

// Program is the command line of a product service with the configuration C.
type Program[C Config] struct {
	Info    product.Info
	Version string
	// Load reads the configuration file, Peek applies the settings that were
	// changed in the web interface.
	Load func(path string) (C, error)
	Peek func(C) (C, error)
	Open Opener[C]
	// Helper runs an action of the certificate helper, which the service
	// starts as root through doas(1).
	Helper func(cfg C, action string, in io.Reader, out io.Writer) error
	// Tools are further options; they need no configuration.
	Tools []Tool
	// Serve runs the service until ctx is cancelled.
	Serve func(ctx context.Context, cfg C, logger *slog.Logger) error
}

// Opener opens the database of the configuration.
type Opener[C any] func(ctx context.Context, cfg C) (*store.Store, error)

// Tool is an option that does something else than serving.
type Tool struct {
	Name, Usage string
	Run         func(in io.Reader, out io.Writer) error
}

// Main runs the program and ends the process with status 1 after an error.
func (p Program[C]) Main() {
	if err := p.run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", p.Info.Service, err)
		os.Exit(1)
	}
}

func (p Program[C]) run(args []string) error {
	flags := flag.NewFlagSet(p.Info.Service, flag.ExitOnError)
	configPath := flags.String("config", "/etc/"+p.Info.Service+"/config.yaml", "path of the configuration file")
	hashPassword := flags.Bool("hash-password", false, "read a password from the terminal or stdin and print its bcrypt hash")
	createUser := flags.String("create-user", "", "create a web interface user with this name (password from terminal or stdin)")
	role := flags.String("role", string(store.RoleAdmin), "roles for -create-user, separated by commas: admin, system, rules, approval, audit or viewer")
	passwordHash := flags.Bool("password-hash", false, "with -create-user: read a bcrypt hash instead of a password from stdin")
	resetFactor := flags.String("reset-second-factor", "", "switch off the second factor of this web interface user")
	checkConfig := flags.Bool("check-config", false, "validate the configuration file and exit")
	showVersion := flags.Bool("version", false, "print the version and exit")
	chosen := make([]*bool, len(p.Tools))
	for i, tool := range p.Tools {
		chosen[i] = flags.Bool(tool.Name, false, tool.Usage)
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *showVersion {
		fmt.Println(p.Version)
		return nil
	}
	for i, tool := range p.Tools {
		if *chosen[i] {
			return tool.Run(os.Stdin, os.Stdout)
		}
	}
	cfg, err := p.Load(*configPath)
	if err != nil {
		return err
	}
	if args = flags.Args(); len(args) > 0 {
		// "<program> -config <file> tls <action>": the certificate helper.
		if len(args) != 2 || args[0] != "tls" {
			return fmt.Errorf("unknown command %q", strings.Join(args, " "))
		}
		return p.Helper(cfg, args[1], os.Stdin, os.Stdout)
	}
	// The password length can be changed in the web interface.
	current, err := p.Peek(cfg)
	if err != nil {
		return err
	}
	open := func(ctx context.Context) (*store.Store, error) { return p.Open(ctx, cfg) }
	switch {
	case *checkConfig:
		if err := cfg.CheckEnvironment(); err != nil {
			return err
		}
		fmt.Println("configuration OK")
		return nil
	case *hashPassword:
		return printPasswordHash(current.Common())
	case *createUser != "" && *passwordHash:
		return addUserWithHash(current.Common(), *createUser, *role, open)
	case *createUser != "":
		return addUser(current.Common(), *createUser, *role, open)
	case *resetFactor != "":
		return resetSecondFactor(*resetFactor, open)
	}
	return p.serve(cfg)
}

func (p Program[C]) serve(cfg C) error {
	if os.Geteuid() == 0 {
		return errors.New("refusing to run as root; start the service as its own unprivileged user")
	}
	if err := cfg.CheckEnvironment(); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return p.Serve(ctx, cfg, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))
}
