package youtube

import (
	"errors"
	"strings"
	"testing"
)

func TestOwnerErrorTable(t *testing.T) {
	const held = "rate_limited: retry after 2026-12-29T11:04:00Z"
	for name, tc := range map[string]struct {
		answer reply
		want   string
		// next is how many requests the next call sends.
		next int
		dead bool
	}{
		"429":              {tooMany, held, 0, false},
		"signed out":       {signedOut, `needs_import: youtube account "brand" needs a new cookie import`, 0, true},
		"HTTP 401":         {reply{status: 401}, "needs_import: ", 0, true},
		"challenge":        {challenge, `needs_import: youtube asks for a verification of account "brand"`, 0, true},
		"blocked address":  {blocked, held, 0, false},
		"HTTP 403":         {reply{status: 403}, `unavailable: youtube does not permit this for account "brand"`, 1, false},
		"HTTP 503":         {reply{status: 503}, "upstream: youtube answered HTTP 503", 1, false},
		"unknown layout":   {in(`"x":1`), "upstream: youtube call failed", 1, false},
		"no login marker":  {reply{body: `{"x":1}`}, "upstream: youtube call failed", 1, false},
		"no answer at all": {reply{err: errors.New("fake network failure")}, "upstream: youtube call failed", 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.imported(t)
			h.fake.on(pHistory, tc.answer)
			args := map[string]any{"feed": feedHistory}
			h.toolError(t, feedTool, args, tc.want)
			if h.dead(t) != tc.dead {
				t.Errorf("dead = %v, want %v", h.dead(t), tc.dead)
			}
			if got := h.sentBy(func() { h.callTool(t, feedTool, args) }); got != tc.next {
				t.Errorf("the next call sent %d requests, want %d", got, tc.next)
			}
			if strings.Contains(h.logs.String(), testSID) {
				t.Errorf("the logs hold a cookie:\n%s", h.logs)
			}
			// The hold or the dead session of the Owner does not stop a public tool.
			h.fake.on(pSearch, list(videoItem))
			h.result(t, searchTool, map[string]any{"query": "steam"}, new(searchOut))
		})
	}
}

// A 401 of Studio marks the Account only when youtube.com is signed out too.
func TestStudioRefusal(t *testing.T) {
	for name, tc := range map[string]struct {
		site reply
		want string
		dead bool
	}{
		"site signed in":          {accountMenu("Ada", ownChannel), `unavailable: youtube studio refuses the session of account "brand"`, false},
		"site fails":              {reply{status: 503}, "unavailable: youtube studio refuses the session", false},
		"site asks for a check":   {challenge, "unavailable: youtube studio refuses the session", false},
		"site blocks the address": {blocked, "rate_limited: retry after 2026-12-29T11:04:00Z", false},
		"site asks for a pause":   {tooMany, "rate_limited: retry after 2026-12-29T11:04:00Z", false},
		"site signed out":         {signedOut, `needs_import: youtube account "brand" needs a new cookie import`, true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.imported(t)
			h.fake.on(pAnalytics, reply{status: 401})
			h.fake.on(pMe, tc.site)
			if n := h.sentBy(func() { h.toolError(t, "youtube_get_channel_stats", nil, tc.want) }); n != 2 {
				t.Errorf("sent %d requests, want the query and the check", n)
			}
			if h.dead(t) != tc.dead {
				t.Errorf("dead = %v, want %v", h.dead(t), tc.dead)
			}
		})
	}
}

func TestPublicErrorTable(t *testing.T) {
	const held = "rate_limited: retry after 2026-12-29T10:05:00Z"
	playability := func(status, reason string) reply {
		return reply{body: `{"playabilityStatus":{"status":"` + status + `","reason":"` + reason + `"}}`}
	}
	for name, tc := range map[string]struct {
		answer reply
		want   string
		next   int
	}{
		"429":       {tooMany, held, 0},
		"challenge": {challenge, held, 0},
		"blocked":   {blocked, held, 0},
		"bot check": {playability("LOGIN_REQUIRED", "Sign in to confirm you're not a bot"), held, 0},
		"no video":  {playability("ERROR", "This video is unavailable"), "unavailable: the video is private, removed", 1},
		"login":     {reply{status: 401}, "unavailable: youtube shows this to signed-in users only", 1},
		"HTTP 404":  {reply{status: 404}, "not_found: ", 1},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.imported(t)
			h.fake.on(pPlayer, tc.answer)
			args := map[string]any{"video": testVideo}
			h.toolError(t, "youtube_get_video", args, tc.want)
			if got := h.sentBy(func() { h.callTool(t, "youtube_get_video", args) }); got != tc.next {
				t.Errorf("the next call sent %d requests, want %d", got, tc.next)
			}
			if h.dead(t) {
				t.Error("a public call marked the Account of the Owner")
			}
			h.fake.on(pHistory, list(videoItem))
			h.result(t, feedTool, map[string]any{"feed": feedHistory}, new(videosOut))
		})
	}
}

func TestUnknownAndDeadAccountsSendNothing(t *testing.T) {
	h := newHarness(t)
	if n := h.sentBy(func() { h.toolError(t, feedTool, nil, `needs_import: youtube account "brand" is not imported`) }); n != 0 {
		t.Errorf("sent %d requests", n)
	}
	h.imported(t)
	h.markDead(t)
	if n := h.sentBy(func() {
		for range maxBurst + 1 { // a call that took a token would wait at the end
			h.toolError(t, feedTool, nil, "needs_import: ")
		}
	}); n != 0 || h.clock.slept != 0 {
		t.Errorf("sent %d requests, waited %v", n, h.clock.slept)
	}
}
