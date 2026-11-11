// Command reach-mcp is the MCP server that gives Agents curated tools on the
// Owner's Platform Accounts, plus the admin commands that run next to it.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
)

const (
	defaultConfig      = "/etc/reach-mcp/config.yaml"
	defaultDB          = "/data/reach.db"
	defaultAdminSocket = "/run/reach-mcp/admin.sock"
	defaultListen      = ":8080"
)

const usage = `usage: reach-mcp <command> [flags]

commands:
  serve                                         run the MCP server
  account import <platform> --account <name>    import an Account from a session cookie
  account list                                  list the stored Accounts
  token hash                                    print the SHA-256 digest of a token read from stdin

Run "reach-mcp <command> -h" for the flags of a command.
`

// errNotImplemented marks a subcommand whose flags exist but whose behaviour
// lands in a later task of the phase 1 change.
var errNotImplemented = errors.New("not implemented yet")

type serveOptions struct {
	Config      string
	DB          string
	AdminSocket string
	Listen      string
}

type accountImportOptions struct {
	Platform    string
	Account     string
	CookieFile  string
	AdminSocket string
}

type accountListOptions struct {
	AdminSocket string
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	switch {
	case err == nil:
	case errors.Is(err, flag.ErrHelp):
	default:
		fmt.Fprintln(os.Stderr, "reach-mcp:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out, errOut io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(errOut, usage)
		return errors.New("a command is required")
	}
	switch cmd, rest := args[0], args[1:]; cmd {
	case "-h", "-help", "--help", "help":
		fmt.Fprint(out, usage)
		return nil
	case "serve":
		if _, err := parseServe(rest, errOut); err != nil {
			return err
		}
		return fmt.Errorf("serve: %w", errNotImplemented)
	case "account":
		return runAccount(ctx, rest, os.Stdin, out, errOut)
	case "token":
		return runToken(rest, errOut)
	default:
		fmt.Fprint(errOut, usage)
		return fmt.Errorf("unknown command %q", cmd)
	}
}

func runAccount(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) error {
	if len(args) == 0 {
		return errors.New("account: a subcommand is required (import or list)")
	}
	switch sub, rest := args[0], args[1:]; sub {
	case "import":
		o, err := parseAccountImport(rest, errOut)
		if err != nil {
			return err
		}
		return runAccountImport(ctx, o, in, out)
	case "list":
		o, err := parseAccountList(rest, errOut)
		if err != nil {
			return err
		}
		return runAccountList(ctx, o, out)
	default:
		return fmt.Errorf("account: unknown subcommand %q (want import or list)", sub)
	}
}

func runToken(args []string, errOut io.Writer) error {
	if len(args) == 0 || args[0] != "hash" {
		return errors.New("token: the only subcommand is hash")
	}
	fs := newFlagSet("token hash", errOut)
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("token hash: takes no arguments; it reads the token from stdin")
	}
	return fmt.Errorf("token hash: %w", errNotImplemented)
}

func parseServe(args []string, errOut io.Writer) (serveOptions, error) {
	var o serveOptions
	fs := newFlagSet("serve", errOut)
	fs.StringVar(&o.Config, "config", defaultConfig, "path of the config file")
	fs.StringVar(&o.DB, "db", defaultDB, "path of the SQLite database")
	fs.StringVar(&o.AdminSocket, "admin-socket", defaultAdminSocket, "path of the admin Unix socket")
	fs.StringVar(&o.Listen, "listen", defaultListen, "address of the MCP HTTP listener")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() != 0 {
		return o, fmt.Errorf("serve: unexpected arguments %q", fs.Args())
	}
	return o, nil
}

func parseAccountImport(args []string, errOut io.Writer) (accountImportOptions, error) {
	var o accountImportOptions
	fs := newFlagSet("account import", errOut)
	fs.StringVar(&o.Account, "account", "", "Account name on the Platform (required)")
	fs.StringVar(&o.CookieFile, "cookie-file", "", "file that holds the session cookie (default: stdin)")
	fs.StringVar(&o.AdminSocket, "admin-socket", defaultAdminSocket, "path of the admin Unix socket")
	positional, err := parseInterleaved(fs, args)
	if err != nil {
		return o, err
	}
	if len(positional) != 1 {
		return o, errors.New("account import: exactly one platform is required")
	}
	o.Platform = positional[0]
	if o.Account == "" {
		return o, errors.New("account import: --account is required")
	}
	return o, nil
}

func parseAccountList(args []string, errOut io.Writer) (accountListOptions, error) {
	var o accountListOptions
	fs := newFlagSet("account list", errOut)
	fs.StringVar(&o.AdminSocket, "admin-socket", defaultAdminSocket, "path of the admin Unix socket")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() != 0 {
		return o, fmt.Errorf("account list: unexpected arguments %q", fs.Args())
	}
	return o, nil
}

func newFlagSet(name string, errOut io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("reach-mcp "+name, flag.ContinueOnError)
	fs.SetOutput(errOut)
	return fs
}

// parseInterleaved parses flags that may come before or after the positional
// arguments, so "account import reddit --account JDoe42" works. The standard
// flag package stops at the first positional argument.
func parseInterleaved(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return positional, nil
		}
		positional = append(positional, fs.Arg(0))
		args = fs.Args()[1:]
	}
}
