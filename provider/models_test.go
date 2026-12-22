package provider_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/provider"
)

const listKey = "sk-list-canary-0123456789"

func listFrom(t *testing.T, p config.ResolvedProvider, h http.HandlerFunc) provider.ModelList {
	t.Helper()
	srv := httptest.NewServer(h)
	defer srv.Close()
	p.BaseURL = srv.URL + p.BaseURL
	list, err := provider.ListModels(t.Context(), p, listKey, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestListModelsSpeaksTheProviderProtocol(t *testing.T) {
	list := listFrom(t, config.ResolvedProvider{Package: config.PackageOpenAICompatible, BaseURL: "/v1/"}, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer "+listKey {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		fmt.Fprintf(w, `{"data":[{"id":"a"},{"id":"a"},{"id":" "},{"id":"b"},{"id":"echo-%s"},{"id":%q}]}`, listKey, strings.Repeat("x", 300))
	})
	if !slices.Equal(list.IDs, []string{"a", "b"}) || list.Truncated || list.Failure != "" {
		t.Fatalf("openai list %+v", list)
	}

	list = listFrom(t, config.ResolvedProvider{Package: config.PackageAnthropicMessages, Headers: map[string]string{"anthropic-version": "2099-01-01"}}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("x-api-key") != listKey || r.Header.Get("anthropic-version") != "2099-01-01" || r.Header.Get("Authorization") != "" {
			t.Errorf("anthropic request %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"data":null}`)
	})
	if list.IDs == nil || len(list.IDs) != 0 || list.Failure != "" {
		t.Fatalf("an empty list is a success: %+v", list)
	}

	list = listFrom(t, config.ResolvedProvider{}, func(w http.ResponseWriter, _ *http.Request) {
		var b strings.Builder
		for i := range 501 {
			fmt.Fprintf(&b, `,{"id":"m%d"}`, i)
		}
		fmt.Fprintf(w, `{"data":[%s]}`, b.String()[1:])
	})
	if len(list.IDs) != 500 || !list.Truncated {
		t.Fatalf("bounded list: %d %t", len(list.IDs), list.Truncated)
	}
}

func TestListModelsClassifiesFailures(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
		want   provider.ModelList
	}{
		"401":        {401, listKey, provider.ModelList{Failure: provider.ListUnauthorized, HTTPStatus: 401}},
		"403":        {403, listKey, provider.ModelList{Failure: provider.ListUnauthorized, HTTPStatus: 403}},
		"500":        {500, listKey, provider.ModelList{Failure: provider.ListUpstreamStatus, HTTPStatus: 500}},
		"html":       {200, "<html>" + listKey, provider.ModelList{Failure: provider.ListInvalidResponse}},
		"no list":    {200, `{"error":"` + listKey + `"}`, provider.ModelList{Failure: provider.ListInvalidResponse}},
		"wrong type": {200, `{"data":"x"}`, provider.ModelList{Failure: provider.ListInvalidResponse}},
	} {
		got := listFrom(t, config.ResolvedProvider{}, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(c.status)
			fmt.Fprint(w, c.body)
		})
		if len(got.IDs) != 0 || got.Failure != c.want.Failure || got.HTTPStatus != c.want.HTTPStatus {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestListModelsNeverFollowsARedirect(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the redirect target was asked") }))
	defer other.Close()
	list := listFrom(t, config.ResolvedProvider{Package: config.PackageAnthropicMessages}, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	})
	if list.Failure != provider.ListUpstreamStatus || list.HTTPStatus != http.StatusTemporaryRedirect {
		t.Fatalf("redirect: %+v", list)
	}
}

func TestListModelsTimeoutCancelAndAddress(t *testing.T) {
	release, started := make(chan struct{}), make(chan struct{}, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow-body/models" {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
		}
		started <- struct{}{}
		<-release
	}))
	defer srv.Close()
	defer close(release)
	for _, path := range []string{"", "/slow-body"} {
		list, err := provider.ListModels(t.Context(), config.ResolvedProvider{BaseURL: srv.URL + path}, "", 50*time.Millisecond)
		if err != nil || list.Failure != provider.ListTimeout {
			t.Fatalf("timeout %q: %+v %v", path, list, err)
		}
		<-started
	}

	ctx, cancel := context.WithCancel(t.Context())
	go func() { <-started; cancel() }()
	if _, err := provider.ListModels(ctx, config.ResolvedProvider{BaseURL: srv.URL}, "", time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}

	closed := httptest.NewServer(nil)
	closed.Close()
	if list, err := provider.ListModels(t.Context(), config.ResolvedProvider{BaseURL: closed.URL}, listKey, time.Second); err != nil || list.Failure != provider.ListUnreachable {
		t.Fatalf("closed port: %+v %v", list, err)
	}
	for _, base := range []string{"", "ftp://h/" + listKey, "http://%zz" + listKey, "no-scheme", "http://user:" + listKey + "@127.0.0.1:1"} {
		if _, err := provider.ListModels(t.Context(), config.ResolvedProvider{BaseURL: base}, listKey, time.Second); !errors.Is(err, config.ErrInvalidConfig) || strings.Contains(err.Error(), listKey) {
			t.Errorf("address %q: %v", base, err)
		}
	}
}

// A run prefers endpoint over baseURL; the probe must send the key to that same host.
func TestListModelsAsksTheHostARunUses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/custom/models" {
			t.Errorf("path %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"data":[{"id":"m"}]}`)
	}))
	defer srv.Close()
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the unused baseURL was asked") }))
	defer other.Close()
	for _, c := range []struct {
		pkg, endpoint, base string
		ok                  bool
	}{
		{config.PackageOpenAICompatible, "/custom/chat/completions", other.URL, true},
		{config.PackageOpenAICompatible, "/custom/chat/completions?api-version=1", other.URL, true},
		{config.PackageOpenAICompatible, "/custom/chat/completions/", other.URL, true},
		{config.PackageOpenAICompatible, "/gateway", srv.URL + "/custom", true},
		{config.PackageOpenAICompatible, "/gateway", other.URL, false},
		{config.PackageOpenAICompatible, "/gateway", "", false},
		// The endpoint of another protocol, as after a package change.
		{config.PackageAnthropicMessages, "/custom/chat/completions", other.URL, false},
	} {
		p := config.ResolvedProvider{Package: c.pkg, Endpoint: srv.URL + c.endpoint, BaseURL: c.base}
		list, err := provider.ListModels(t.Context(), p, listKey, 5*time.Second)
		if c.ok && (err != nil || len(list.IDs) != 1) || !c.ok && !errors.Is(err, config.ErrInvalidConfig) {
			t.Errorf("%+v: %+v %v", c, list, err)
		}
	}
}

// A key configured as a header is a credential too, echoed with or without its scheme.
func TestListModelsDropsAnEchoedHeaderCredential(t *testing.T) {
	const token = "header-canary-0123456789"
	p := config.ResolvedProvider{Headers: map[string]string{"Authorization": "Bearer " + token}}
	list := listFrom(t, p, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"data":[{"id":%q},{"id":%q},{"id":"m"}]}`, token, r.Header.Get("Authorization"))
	})
	if !slices.Equal(list.IDs, []string{"m"}) {
		t.Fatalf("%d ids, want only the model", len(list.IDs))
	}
}
