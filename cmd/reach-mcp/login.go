package main

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	gotelegram "github.com/CappyT/go-telegram"
	tstore "github.com/CappyT/go-telegram/store"
	"golang.org/x/term"
	"rsc.io/qr"

	"github.com/CappyT/reach-mcp/internal/config"
)

const (
	// apiIDEnv and apiHashEnv name the variables with the application that the
	// Owner created on https://my.telegram.org.
	apiIDEnv   = "TELEGRAM_API_ID"
	apiHashEnv = "TELEGRAM_API_HASH"

	// loginDeadline is the time of the Owner for all prompts.
	loginDeadline = 10 * time.Minute
	logoutTimeout = 30 * time.Second
)

// runAccountLogin logs in to Telegram in this process and hands the session to
// the server, or to the local accounts, as an import. This process never stores
// the session, and its connection is closed before the import opens one.
func runAccountLogin(ctx context.Context, o accountLoginOptions, in io.Reader, out io.Writer, deps serveDeps) error {
	fail := func(err error) error { return fmt.Errorf("account login: %w", err) }
	if !config.ValidLabel(o.Account) {
		return fail(fmt.Errorf("account %q does not match [a-z0-9-]+", o.Account))
	}
	// The place that stores the Account must be there before the Owner logs in.
	var hand func(ctx context.Context, line string) (string, error)
	if o.Local {
		l, err := openLocalAccounts(ctx, o.Dir, deps)
		if err != nil {
			return fail(err)
		}
		defer l.close()
		hand = func(ctx context.Context, line string) (string, error) {
			return l.importAccount(ctx, o.Platform, o.Account, line)
		}
	} else {
		if _, err := adminCall(ctx, o.AdminSocket, http.MethodGet, adminBaseURL+"/accounts", nil); err != nil {
			return fail(err)
		}
		hand = func(ctx context.Context, line string) (string, error) {
			return adminImport(ctx, o.AdminSocket, o.Platform, o.Account, line)
		}
	}

	ctx, cancel := context.WithTimeout(ctx, loginDeadline)
	defer cancel()
	p := newPrompter(in, deps.logOut)
	apiID, apiHash, err := readApp(ctx, o.AppFile, deps.getenv, p)
	if err != nil {
		return fail(err)
	}
	client, err := gotelegram.New(append([]gotelegram.Option{
		gotelegram.WithStore(&tstore.MemoryStore{}), gotelegram.WithApp(apiID, apiHash),
	}, deps.telegramOpts...)...)
	if err != nil {
		return fail(err)
	}
	defer client.Close()
	login := client.LoginQR
	if o.Phone {
		login = client.Login
	}
	if _, _, err := login(ctx, o.Account, p.prompts()); err != nil {
		return fail(err)
	}
	line, err := client.Export(ctx, o.Account)
	if err != nil {
		return fail(err)
	}
	stored, err := hand(ctx, line)
	if err != nil {
		// Nobody can use the new session now, so it must not stay active.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), logoutTimeout)
		defer cancel()
		if client.Logout(ctx, o.Account) != nil {
			err = fmt.Errorf("%w; the new session is still active: end it in the app under Settings > Devices", err)
		}
		return fail(err)
	}
	_, err = fmt.Fprintln(out, stored)
	return err
}

// readApp returns the api_id and the api_hash from file, else from the
// environment, else from a prompt. No error holds a value.
func readApp(ctx context.Context, file string, getenv func(string) string, p *prompter) (int, string, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	var id, hash string
	var err error
	if file != "" {
		data, readErr := os.ReadFile(file)
		if readErr != nil {
			return 0, "", readErr
		}
		if f := strings.Fields(string(data)); len(f) == 2 {
			id, hash = f[0], f[1]
		} else {
			return 0, "", fmt.Errorf("%s does not hold the api_id and the api_hash on two lines", file)
		}
	} else {
		id, hash = getenv(apiIDEnv), getenv(apiHashEnv)
	}
	if id == "" {
		fmt.Fprintln(p.out, "Telegram needs an application of your own: create it on https://my.telegram.org under API development tools.")
		if id, err = p.ask(ctx, "api_id: "); err != nil {
			return 0, "", err
		}
	}
	if hash == "" {
		if hash, err = p.secret(ctx, "api_hash: "); err != nil {
			return 0, "", err
		}
	}
	n, err := strconv.Atoi(strings.TrimSpace(id))
	if err != nil || n <= 0 {
		return 0, "", errors.New("the api_id is not a number")
	}
	return n, strings.TrimSpace(hash), nil
}

// prompter asks the Owner on a terminal, or reads the answers line by line from
// a pipe.
type prompter struct {
	in  *bufio.Reader
	out io.Writer
	// fd is the terminal, or -1.
	fd int
}

func newPrompter(in io.Reader, out io.Writer) *prompter {
	p := &prompter{in: bufio.NewReader(in), out: out, fd: -1}
	if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		p.fd = int(f.Fd())
	}
	return p
}

func (p *prompter) ask(ctx context.Context, question string) (string, error) {
	return p.read(ctx, question, func() (string, error) {
		line, err := p.in.ReadString('\n')
		if errors.Is(err, io.EOF) && line != "" {
			err = nil
		}
		return line, err
	})
}

// secret is ask without an echo on a terminal.
func (p *prompter) secret(ctx context.Context, question string) (string, error) {
	if p.fd < 0 {
		return p.ask(ctx, question)
	}
	state, err := term.GetState(p.fd)
	if err != nil {
		return "", err
	}
	answer, err := p.read(ctx, question, func() (string, error) {
		line, err := term.ReadPassword(p.fd)
		return string(line), err
	})
	fmt.Fprintln(p.out)
	// A signal leaves the read behind, with the echo still off.
	return answer, errors.Join(err, term.Restore(p.fd, state))
}

// read returns when ctx ends, because a read of the terminal does not.
func (p *prompter) read(ctx context.Context, question string, line func() (string, error)) (string, error) {
	fmt.Fprint(p.out, question)
	type answer struct {
		text string
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		text, err := line()
		done <- answer{strings.TrimSpace(text), err}
	}()
	select {
	case a := <-done:
		if a.err != nil {
			return "", fmt.Errorf("no answer on stdin: %w", a.err)
		}
		return a.text, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (p *prompter) prompts() gotelegram.Prompts {
	return gotelegram.Prompts{
		Phone: func(ctx context.Context) (string, error) {
			return p.ask(ctx, "phone number, with + and the country code: ")
		},
		Code: func(ctx context.Context, r gotelegram.CodeRequest) (string, error) {
			return p.secret(ctx, again(r.Retry)+"code that Telegram sent by "+strings.ReplaceAll(r.Via, "_", " ")+": ")
		},
		Password: func(ctx context.Context, r gotelegram.PasswordRequest) (string, error) {
			return p.secret(ctx, fmt.Sprintf("%stwo-step password (hint %q): ", again(r.Retry), cmp.Or(r.Hint, "none")))
		},
		ShowQR: func(_ context.Context, c gotelegram.QRCode) error {
			code, err := qr.Encode(c.URL, qr.L)
			if err != nil {
				return errors.New("the QR code cannot be drawn")
			}
			_, err = fmt.Fprintf(p.out, "%s\nScan the code with the Telegram app: Settings > Devices > Link Desktop Device. A new code follows when it expires.\n", drawQR(code))
			return err
		},
	}
}

func again(retry bool) string {
	if retry {
		return "wrong, try again: "
	}
	return ""
}

// drawQR puts two rows of the code in one line of text. It sets the colors,
// because a scanner needs dark on light with a border.
func drawQR(c *qr.Code) string {
	const border = 4
	var b strings.Builder
	for y := -border; y < c.Size+border; y += 2 {
		b.WriteString("\x1b[30;107m")
		for x := -border; x < c.Size+border; x++ {
			switch upper, lower := c.Black(x, y), c.Black(x, y+1); {
			case upper && lower:
				b.WriteRune('\u2588')
			case upper:
				b.WriteRune('\u2580')
			case lower:
				b.WriteRune('\u2584')
			default:
				b.WriteByte(' ')
			}
		}
		b.WriteString("\x1b[0m\n")
	}
	return b.String()
}
