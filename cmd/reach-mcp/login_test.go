package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	gotelegram "github.com/CappyT/go-telegram"
	"github.com/CappyT/go-telegram/telegramtest"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"rsc.io/qr"
)

const (
	fakeAPIHash  = "0123456789abcdef0123456789abcdef"
	fakePhone    = "+10000000001"
	fakePassword = "fake two-step password"
)

func telegramOptions(srv *telegramtest.Server) []gotelegram.Option {
	return []gotelegram.Option{gotelegram.WithInvoker(srv), gotelegram.WithPace(0, 1)}
}

// loginTo runs account login with the answers on stdin, one per line, and
// returns what it prints on stdout and on stderr.
func loginTo(t *testing.T, srv *telegramtest.Server, o accountLoginOptions, env map[string]string, answers ...string) (out, prompts string, err error) {
	t.Helper()
	o.Platform, o.Account = "telegram", "main"
	var stdout strings.Builder
	stderr := &syncBuffer{}
	err = runAccountLogin(t.Context(), o, strings.NewReader(strings.Join(answers, "\n")), &stdout, serveDeps{
		logOut: stderr, telegramOpts: telegramOptions(srv), getenv: func(name string) string { return env[name] },
	})
	return strings.TrimSpace(stdout.String()), stderr.String(), err
}

var appEnv = map[string]string{apiIDEnv: "12345678", apiHashEnv: fakeAPIHash}

func TestLoginByPhoneStoresALocalAccount(t *testing.T) {
	srv := telegramtest.NewServer()
	dir := t.TempDir()
	out, prompts, err := loginTo(t, srv, accountLoginOptions{Local: true, Dir: dir, Phone: true}, appEnv,
		fakePhone, "00000", telegramtest.LoginCode)
	if err != nil || out != "main" {
		t.Fatalf("account login = %q, %v\n%s", out, err, prompts)
	}
	if !strings.Contains(prompts, "code that Telegram sent by app: ") || !strings.Contains(prompts, "wrong, try again: ") {
		t.Errorf("prompts = %q", prompts)
	}
	for _, secret := range []string{fakeAPIHash, fakePhone, telegramtest.LoginCode} {
		if strings.Contains(prompts, secret) {
			t.Errorf("stderr holds %q", secret)
		}
	}
	cs := startLocal(t, localOptions{Dir: dir}, serveDeps{telegramOpts: telegramOptions(srv)})
	if text, failed := callText(t, cs, "telegram_list_chats", nil); failed {
		t.Errorf("telegram_list_chats after the login = %s", text)
	}
}

func TestLoginReadsTheApplication(t *testing.T) {
	file := filepath.Join(t.TempDir(), "app")
	if err := os.WriteFile(file, []byte("12345678\n"+fakeAPIHash+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(t.TempDir(), "broken")
	if err := os.WriteFile(broken, []byte(fakeAPIHash), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		file    string
		env     map[string]string
		answers []string
		failure string
	}{
		"file":                     {file: file},
		"file before environment":  {file: file, env: map[string]string{apiIDEnv: "1", apiHashEnv: "other"}},
		"environment":              {env: appEnv},
		"prompt":                   {answers: []string{"12345678", fakeAPIHash}},
		"id from env, hash prompt": {env: map[string]string{apiIDEnv: "12345678"}, answers: []string{fakeAPIHash}},
		"no such file":             {file: file + "-nope", failure: "no such file"},
		"one value in the file":    {file: broken, failure: "does not hold the api_id and the api_hash on two lines"},
		"swapped values":           {answers: []string{fakeAPIHash, "12345678"}, failure: "the api_id is not a number"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := telegramtest.NewServer()
			var got *tg.AuthSendCodeRequest
			srv.Handle("auth.sendCode", func(req bin.Object) (bin.Encoder, error) {
				got = req.(*tg.AuthSendCodeRequest)
				return &tg.AuthSentCode{Type: &tg.AuthSentCodeTypeSMS{Length: 5}, PhoneCodeHash: "hash"}, nil
			})
			_, prompts, err := loginTo(t, srv, accountLoginOptions{Local: true, Dir: t.TempDir(), Phone: true, AppFile: tc.file}, tc.env,
				append(tc.answers, fakePhone, telegramtest.LoginCode)...)
			if tc.failure != "" {
				if err == nil || !strings.Contains(err.Error(), tc.failure) || strings.Contains(err.Error(), fakeAPIHash) || got != nil {
					t.Errorf("err = %v, want %q before any request", err, tc.failure)
				}
				return
			}
			if err != nil {
				t.Fatalf("account login: %v\n%s", err, prompts)
			}
			if got.APIID != 12345678 || got.APIHash != fakeAPIHash {
				t.Errorf("application = %d %q", got.APIID, got.APIHash)
			}
		})
	}
}

// scanned answers a QR login as if the Owner scans the first code.
func scanned(srv *telegramtest.Server, after func() (bin.Encoder, error)) {
	asked := false
	srv.Handle("auth.exportLoginToken", func(bin.Object) (bin.Encoder, error) {
		if asked {
			return after()
		}
		asked = true
		return &tg.AuthLoginToken{Token: []byte("fake-login-token"), Expires: int(time.Now().Add(time.Second).Unix())}, nil
	})
}

func TestLoginByQRThroughTheAdminSocket(t *testing.T) {
	srv := telegramtest.NewServer()
	h := startServeWith(t, serveSetup{accounts: "[telegram/main]", toolsets: "[read, dm]", telegram: telegramOptions(srv)})
	scanned(srv, func() (bin.Encoder, error) {
		return &tg.AuthLoginTokenSuccess{Authorization: &tg.AuthAuthorization{User: &tg.User{Self: true, ID: telegramtest.SelfID, FirstName: "Ada"}}}, nil
	})
	out, prompts, err := loginTo(t, srv, accountLoginOptions{AdminSocket: h.socket}, appEnv)
	if err != nil || out != "main" {
		t.Fatalf("account login = %q, %v", out, err)
	}
	if !strings.Contains(prompts, "\u2580") || !strings.Contains(prompts, "Settings > Devices > Link Desktop Device") {
		t.Errorf("no QR code in %q", prompts)
	}
	if text, failed := callText(t, h.connect(t), "telegram_list_chats", nil); failed {
		t.Errorf("telegram_list_chats after the login = %s", text)
	}
	for _, where := range []string{prompts, h.logs.String()} {
		if strings.Contains(where, "tg://") || strings.Contains(where, fakeAPIHash) {
			t.Error("the output or the logs hold the login link or the api_hash")
		}
	}
}

// passwordPrime is the prime that Telegram uses for the two-step check.
const passwordPrime = "c71caeb9c6b1c9048e6c522f70f13f73980d40238e3e21c14934d037563d930f" +
	"48198a0aa7c14058229493d22530f4dbfa336f6e0ac925139543aed44cce7c37" +
	"20fd51f69458705ac68cd4fe6b6b13abdc9746512969328454f18faf8c595f64" +
	"2477fe96bb2a941d5bcd1d4ac8cc49880708fa9b378e3c4f3a9060bee67cf9a4" +
	"a4a695811051907e162753b56b0f6b410dba74d8a84b2a14b3144e0ef1284754" +
	"fd17ed950d5965b4b9dd46582db1178d169c6bc465b0d6ff9ca3928fef5b9ae4" +
	"e418fc15e83ebea0f87fa9ff5eed70050ded2849f47bf959d956850ce929851f" +
	"0d8115f635b105ee2e4e15d04b2454bf6f4fadf034b10403119cd8e3b92fcc5b"

func TestLoginAsksForTheTwoStepPassword(t *testing.T) {
	prime, err := hex.DecodeString(passwordPrime)
	if err != nil {
		t.Fatal(err)
	}
	srv := telegramtest.NewServer()
	scanned(srv, func() (bin.Encoder, error) { return nil, tgerr.New(401, "SESSION_PASSWORD_NEEDED") })
	srv.Handle("account.getPassword", func(bin.Object) (bin.Encoder, error) {
		algo := &tg.PasswordKdfAlgoSHA256SHA256PBKDF2HMACSHA512iter100000SHA256ModPow{Salt1: []byte("a"), Salt2: []byte("b"), G: 3, P: prime}
		p := &tg.AccountPassword{HasPassword: true, Hint: "fake hint", NewAlgo: algo, NewSecureAlgo: &tg.SecurePasswordKdfAlgoUnknown{}, SecureRandom: []byte{1}}
		p.SetCurrentAlgo(algo)
		p.SetSRPB(bytes.Repeat([]byte{5}, 256))
		p.SetSRPID(1)
		return p, nil
	})
	checks := 0
	srv.Handle("auth.checkPassword", func(bin.Object) (bin.Encoder, error) {
		if checks++; checks == 1 {
			return nil, tgerr.New(400, "PASSWORD_HASH_INVALID")
		}
		return &tg.AuthAuthorization{User: &tg.User{Self: true, ID: telegramtest.SelfID, FirstName: "Ada"}}, nil
	})
	out, prompts, err := loginTo(t, srv, accountLoginOptions{Local: true, Dir: t.TempDir()}, appEnv, "wrong", fakePassword)
	if err != nil || out != "main" {
		t.Fatalf("account login = %q, %v", out, err)
	}
	const question = `two-step password (hint "fake hint"): `
	if !strings.Contains(prompts, question+"wrong, try again: "+question) || strings.Contains(prompts, fakePassword) {
		t.Error("the password was not asked twice, or stderr holds it")
	}
}

func TestALoginThatCannotBeStoredEnds(t *testing.T) {
	for name, tc := range map[string]struct {
		logout bool
		want   string
	}{
		"logged out":      {true, "account login: "},
		"still logged in": {false, "the new session is still active: end it in the app under Settings > Devices"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := telegramtest.NewServer()
			srv.Fail("users.getFullUser", 500, "FAKE_ERROR")
			srv.Fail("users.getUsers", 500, "FAKE_ERROR")
			if !tc.logout {
				srv.Fail("auth.logOut", 500, "FAKE_ERROR")
			}
			out, _, err := loginTo(t, srv, accountLoginOptions{Local: true, Dir: t.TempDir(), Phone: true}, appEnv, fakePhone, telegramtest.LoginCode)
			if err == nil || !strings.Contains(err.Error(), tc.want) || out != "" {
				t.Errorf("account login = %q, %v, want %q", out, err, tc.want)
			}
			if tc.logout && strings.Contains(err.Error(), "still active") {
				t.Errorf("err = %v after a logout", err)
			}
			if !slices.Contains(srv.Calls(), "auth.logOut") {
				t.Errorf("no logout in %v", srv.Calls())
			}
		})
	}
}

func TestLoginAsksNothingWithoutAPlaceForTheAccount(t *testing.T) {
	srv := telegramtest.NewServer()
	_, prompts, err := loginTo(t, srv, accountLoginOptions{AdminSocket: filepath.Join(t.TempDir(), "admin.sock"), Phone: true}, nil, "12345678")
	if err == nil || prompts != "" || len(srv.Calls()) != 0 {
		t.Errorf("err = %v, prompts = %q, calls = %v", err, prompts, srv.Calls())
	}
}

func TestAPromptEndsWithItsContext(t *testing.T) {
	in, w := io.Pipe()
	defer w.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := newPrompter(in, io.Discard).ask(ctx, "code: "); !errors.Is(err, ctx.Err()) || err == nil {
		t.Errorf("ask = %v, want the end of the context", err)
	}
}

// The drawing must hold the modules of the code: a scanner sees two rows in
// each line of text.
func TestDrawQRKeepsEachModule(t *testing.T) {
	code, err := qr.Encode("tg://login?token=ZmFrZQ", qr.L)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(drawQR(code), "\n"), "\n")
	for i, line := range lines {
		row := []rune(strings.TrimSuffix(strings.TrimPrefix(line, "\x1b[30;107m"), "\x1b[0m"))
		if len(row) != code.Size+8 {
			t.Fatalf("line %d has %d modules, want %d", i, len(row), code.Size+8)
		}
		for j, r := range row {
			x, y := j-4, 2*i-4
			if upper := r == '\u2588' || r == '\u2580'; upper != code.Black(x, y) {
				t.Fatalf("module %d,%d is wrong", x, y)
			}
			if lower := r == '\u2588' || r == '\u2584'; lower != code.Black(x, y+1) {
				t.Fatalf("module %d,%d is wrong", x, y+1)
			}
		}
	}
}
