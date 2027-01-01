// Command reach-mcp is the MCP server that gives Agents curated tools on the
// Owner's Platform Accounts, plus the admin commands that run next to it.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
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
  local                                         run the MCP server for one user, over stdin and stdout
  serve                                         run the MCP server for many clients, over HTTP
  account import <platform> --account <name>    import an Account from a session cookie
  account login telegram --account <name>       log in to Telegram, which has no session cookie
  account list                                  list the stored Accounts
  token hash                                    print the SHA-256 digest of a token read from stdin

The account commands talk to a running "serve". With --local they work on the
accounts of "local", and no server has to run.

Run "reach-mcp <command> -h" for the flags of a command.
`

type serveOptions struct {
	Config      string
	DB          string
	AdminSocket string
	Listen      string
	LogLevel    slog.Level
}

type localOptions struct {
	Dir      string
	Config   string
	Write    bool
	LogLevel slog.Level
}

type accountImportOptions struct {
	Platform    string
	Account     string
	CookieFile  string
	AdminSocket string
	Local       bool
	Dir         string
}

type accountLoginOptions struct {
	Platform    string
	Account     string
	Phone       bool
	AppFile     string
	AdminSocket string
	Local       bool
	Dir         string
}

type accountListOptions struct {
	AdminSocket string
	Local       bool
	Dir         string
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
	case "local":
		o, err := parseLocal(rest, errOut)
		if err != nil {
			return err
		}
		return runLocal(ctx, o, os.Stdin, out, serveDeps{logOut: errOut})
	case "serve":
		o, err := parseServe(rest, errOut)
		if err != nil {
			return err
		}
		return runServe(ctx, o, serveDeps{logOut: out})
	case "account":
		return runAccount(ctx, rest, os.Stdin, out, errOut)
	case "token":
		return runToken(rest, os.Stdin, out, errOut)
	default:
		fmt.Fprint(errOut, usage)
		return fmt.Errorf("unknown command %q", cmd)
	}
}

func runAccount(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) error {
	if len(args) == 0 {
		return errors.New("account: a subcommand is required (import, login or list)")
	}
	switch sub, rest := args[0], args[1:]; sub {
	case "import":
		o, err := parseAccountImport(rest, errOut)
		if err != nil {
			return err
		}
		if o.Local {
			return runLocalImport(ctx, o, in, out, serveDeps{logOut: errOut})
		}
		return runAccountImport(ctx, o, in, out)
	case "login":
		o, err := parseAccountLogin(rest, errOut)
		if err != nil {
			return err
		}
		return runAccountLogin(ctx, o, in, out, serveDeps{logOut: errOut})
	case "list":
		o, err := parseAccountList(rest, errOut)
		if err != nil {
			return err
		}
		if o.Local {
			return runLocalList(ctx, o, out, serveDeps{logOut: errOut})
		}
		return runAccountList(ctx, o, out)
	default:
		return fmt.Errorf("account: unknown subcommand %q (want import, login or list)", sub)
	}
}

func parseLocal(args []string, errOut io.Writer) (localOptions, error) {
	var o localOptions
	fs := newFlagSet("local", errOut)
	dirFlag(fs, &o.Dir)
	fs.StringVar(&o.Config, "config", "", "path of the config file (default: config.yaml in --dir, if it exists)")
	fs.BoolVar(&o.Write, "write", false, "add the tools that post, send messages and edit profiles; the MCP client asks you before each write")
	fs.TextVar(&o.LogLevel, "log-level", slog.LevelInfo, "lowest log level: debug, info, warn or error")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() != 0 {
		return o, fmt.Errorf("local: unexpected arguments %q", fs.Args())
	}
	return o, nil
}

func dirFlag(fs *flag.FlagSet, dir *string) {
	fs.StringVar(dir, "dir", "", "directory of the local accounts (default: reach-mcp in the config directory of the user)")
}

func localFlags(fs *flag.FlagSet, local *bool, dir *string) {
	fs.BoolVar(local, "local", false, "work on the local accounts, without a running server")
	dirFlag(fs, dir)
}

func parseServe(args []string, errOut io.Writer) (serveOptions, error) {
	var o serveOptions
	fs := newFlagSet("serve", errOut)
	fs.StringVar(&o.Config, "config", defaultConfig, "path of the config file")
	fs.StringVar(&o.DB, "db", defaultDB, "path of the SQLite database")
	fs.StringVar(&o.AdminSocket, "admin-socket", defaultAdminSocket, "path of the admin Unix socket")
	fs.StringVar(&o.Listen, "listen", defaultListen, "address of the MCP HTTP listener")
	fs.TextVar(&o.LogLevel, "log-level", slog.LevelInfo, "lowest log level: debug, info, warn or error")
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
	localFlags(fs, &o.Local, &o.Dir)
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

func parseAccountLogin(args []string, errOut io.Writer) (accountLoginOptions, error) {
	var o accountLoginOptions
	fs := newFlagSet("account login", errOut)
	fs.StringVar(&o.Account, "account", "", "name to store the Account under (required)")
	fs.BoolVar(&o.Phone, "phone", false, "log in with the phone number and a code (default: with a QR code)")
	fs.StringVar(&o.AppFile, "app-file", "", "file with the api_id and the api_hash on two lines (default: "+apiIDEnv+" and "+apiHashEnv+", else a prompt)")
	fs.StringVar(&o.AdminSocket, "admin-socket", defaultAdminSocket, "path of the admin Unix socket")
	localFlags(fs, &o.Local, &o.Dir)
	positional, err := parseInterleaved(fs, args)
	if err != nil {
		return o, err
	}
	if len(positional) != 1 || positional[0] != "telegram" {
		return o, errors.New("account login: the only platform is telegram, the others take a cookie with account import")
	}
	o.Platform = positional[0]
	if o.Account == "" {
		return o, errors.New("account login: --account is required")
	}
	return o, nil
}

func parseAccountList(args []string, errOut io.Writer) (accountListOptions, error) {
	var o accountListOptions
	fs := newFlagSet("account list", errOut)
	fs.StringVar(&o.AdminSocket, "admin-socket", defaultAdminSocket, "path of the admin Unix socket")
	localFlags(fs, &o.Local, &o.Dir)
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
