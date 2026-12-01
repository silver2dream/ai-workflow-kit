package egress

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

func TestPutLogin(t *testing.T) {
	cases := []struct {
		name   string
		login  string
		secret Secret
		in     http.Header
		want   map[string]string // header → value; "" for absent
	}{
		{
			name: "a Claude subscription", login: LoginAnthropic,
			secret: Secret{Kind: KindToken, Token: "real-token"},
			in:     http.Header{"Anthropic-Beta": {"claude-code-20250219"}},
			want:   map[string]string{"Authorization": "Bearer real-token", "X-Api-Key": "", "Anthropic-Beta": "claude-code-20250219," + oauthBeta},
		},
		{
			name: "a Claude subscription the container already asked for", login: LoginAnthropic,
			secret: Secret{Kind: KindToken, Token: "real-token"},
			in:     http.Header{"Anthropic-Beta": {"claude-code-20250219, " + oauthBeta + ",effort-2025-11-24"}},
			want:   map[string]string{"Anthropic-Beta": "claude-code-20250219,effort-2025-11-24," + oauthBeta},
		},
		{
			name: "a Claude API key, with the container set up for a token", login: LoginAnthropic,
			secret: Secret{Kind: KindAPIKey, Token: "sk-real"},
			in:     http.Header{"Anthropic-Beta": {"claude-code-20250219," + oauthBeta}},
			want:   map[string]string{"X-Api-Key": "sk-real", "Authorization": "", "Anthropic-Beta": "claude-code-20250219"},
		},
		{
			name: "only the OAuth beta", login: LoginAnthropic,
			secret: Secret{Kind: KindAPIKey, Token: "sk-real"},
			in:     http.Header{"Anthropic-Beta": {oauthBeta}},
			want:   map[string]string{"Anthropic-Beta": ""},
		},
		{
			name: "an OpenAI key", login: LoginOpenAI,
			secret: Secret{Kind: KindAPIKey, Token: "sk-openai"},
			in:     http.Header{},
			want:   map[string]string{"Authorization": "Bearer sk-openai"},
		},
		{
			name: "a ChatGPT login", login: LoginChatGPT,
			secret: Secret{Kind: KindToken, Token: "access", Account: "acct-1"},
			in:     http.Header{},
			want:   map[string]string{"Authorization": "Bearer access", "Chatgpt-Account-Id": "acct-1"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := c.in.Clone()
			if err := putLogin(h, c.login, c.secret); err != nil {
				t.Fatal(err)
			}
			for name, want := range c.want {
				if got := h.Get(name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
		})
	}
}

func TestPutLogin_Refused(t *testing.T) {
	cases := map[string]struct {
		login  string
		secret Secret
	}{
		"no token":                        {LoginAnthropic, Secret{Kind: KindToken}},
		"a Claude login of no kind":       {LoginAnthropic, Secret{Token: "x"}},
		"a ChatGPT login with no account": {LoginChatGPT, Secret{Kind: KindToken, Token: "x"}},
		"a login nobody knows":            {"github", Secret{Kind: KindToken, Token: "x"}},
	}
	for name, c := range cases {
		if err := putLogin(http.Header{}, c.login, c.secret); err == nil {
			t.Errorf("%s: put in", name)
		}
	}
	if err := putLogin(http.Header{}, LoginOpenAI, Secret{}); !errors.Is(err, ErrNoLogin) {
		t.Errorf("an empty login: %v, want ErrNoLogin", err)
	}
}

// Whatever login a container sends, none of it reaches a host.
func TestStripLogins(t *testing.T) {
	h := http.Header{}
	for _, name := range credentialHeaders {
		h.Set(name, "from the container")
	}
	h.Set("Content-Type", "application/json")
	stripLogins(h)
	for _, name := range credentialHeaders {
		if h.Get(name) != "" {
			t.Errorf("%s was kept", name)
		}
	}
	if h.Get("Content-Type") == "" {
		t.Error("a header that is no login was taken out")
	}
}

func TestStaticLogins(t *testing.T) {
	logins := StaticLogins{LoginOpenAI: {Kind: KindAPIKey, Token: "k"}, LoginAnthropic: {Kind: KindToken}}
	if s, err := logins.Login(context.Background(), LoginOpenAI); err != nil || s.Token != "k" {
		t.Fatalf("Login(openai) = %+v, %v", s, err)
	}
	for _, name := range []string{LoginAnthropic, LoginChatGPT} {
		if _, err := logins.Login(context.Background(), name); !errors.Is(err, ErrNoLogin) {
			t.Errorf("Login(%s) = %v, want ErrNoLogin", name, err)
		}
	}
}
