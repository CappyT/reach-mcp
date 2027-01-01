package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// adminBaseURL is a placeholder host: the admin client dials the socket.
const adminBaseURL = "http://admin"

func adminClient(socket string) *http.Client {
	var d net.Dialer
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return d.DialContext(ctx, "unix", socket)
		},
	}}
}

// readCookie returns the cookie from file, or from in when file is empty.
func readCookie(file string, in io.Reader) (string, error) {
	if file != "" {
		f, err := os.Open(file)
		if err != nil {
			return "", fmt.Errorf("account import: %w", err)
		}
		defer f.Close()
		in = f
	}
	raw, err := io.ReadAll(in)
	if err != nil {
		return "", fmt.Errorf("account import: read cookie: %w", err)
	}
	cookie := strings.TrimSpace(string(raw))
	if cookie == "" {
		return "", errors.New("account import: the cookie is empty")
	}
	return cookie, nil
}

func runAccountImport(ctx context.Context, o accountImportOptions, in io.Reader, out io.Writer) error {
	cookie, err := readCookie(o.CookieFile, in)
	if err != nil {
		return err
	}
	stored, err := adminImport(ctx, o.AdminSocket, o.Platform, o.Account, cookie)
	if err != nil {
		return fmt.Errorf("account import: %w", err)
	}
	_, err = fmt.Fprintln(out, stored)
	return err
}

// adminImport hands a cookie to the running server and returns the name of the
// stored Account.
func adminImport(ctx context.Context, socket, platform, account, cookie string) (string, error) {
	u := adminBaseURL + "/accounts/" + url.PathEscape(platform) + "/" + url.PathEscape(account)
	body, err := adminCall(ctx, socket, http.MethodPost, u, strings.NewReader(cookie))
	if err != nil {
		return "", err
	}
	var res struct {
		Account string `json:"account"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return "", fmt.Errorf("decode answer: %w", err)
	}
	return res.Account, nil
}

func runAccountList(ctx context.Context, o accountListOptions, out io.Writer) error {
	body, err := adminCall(ctx, o.AdminSocket, http.MethodGet, adminBaseURL+"/accounts", nil)
	if err != nil {
		return fmt.Errorf("account list: %w", err)
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, body, "", "  "); err != nil {
		return fmt.Errorf("account list: decode answer: %w", err)
	}
	_, err = fmt.Fprintln(out, strings.TrimSpace(pretty.String()))
	return err
}

// adminCall sends one admin request and returns the body of a 200 answer.
// Any other answer becomes an error with the server's message.
func adminCall(ctx context.Context, socket, method, u string, body io.Reader) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	resp, err := adminClient(socket).Do(req)
	if err != nil {
		return nil, fmt.Errorf("admin socket %s: %w", socket, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusOK {
		return raw, nil
	}
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &e) != nil || e.Error == "" {
		return nil, fmt.Errorf("admin socket answered %s", resp.Status)
	}
	return nil, fmt.Errorf("%s (HTTP %d)", e.Error, resp.StatusCode)
}
