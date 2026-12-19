package public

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
	"slices"
	"strings"
	"time"
)

// Records sets the TXT record that proves a name, at Cloudflare, DuckDNS or deSEC, with the
// token that Dynamic DNS keeps for the same provider.
type Records struct {
	Token func(provider string) (string, bool)
	HTTP  *http.Client
	Bases map[string]string // replaces the providers' addresses in tests
}

func (r *Records) base(p, usual string) string {
	if b, ok := r.Bases[p]; ok {
		return b
	}
	return usual
}

func (r *Records) client() *http.Client {
	if r.HTTP != nil {
		return r.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

// Set adds the record, or removes it again.
func (r *Records) Set(ctx context.Context, provider, host, value string, set bool) error {
	token, ok := r.Token(provider)
	if !ok || token == "" {
		return fmt.Errorf("there is no token for %s. Add a name of that provider under Dynamic DNS first", provider)
	}
	switch provider {
	case "cloudflare":
		return r.cloudflare(ctx, token, host, value, set)
	case "duckdns":
		return r.duckdns(ctx, token, host, value, set)
	case "desec":
		return r.desec(ctx, token, host, value, set)
	}
	return fmt.Errorf("%q can't set records", provider)
}

func (r *Records) call(ctx context.Context, method, at string, head map[string]string, in, out any) (int, error) {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	q, err := http.NewRequestWithContext(ctx, method, at, body)
	if err != nil {
		return 0, err
	}
	q.Header.Set("Content-Type", "application/json")
	q.Header.Set("User-Agent", "ArkNAS")
	for k, v := range head {
		q.Header.Set(k, v)
	}
	a, err := r.client().Do(q)
	if err != nil {
		return 0, err
	}
	defer a.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(a.Body, 1<<20))
	if out != nil && len(b) > 0 {
		json.Unmarshal(b, out)
	}
	return a.StatusCode, nil
}

func (r *Records) cloudflare(ctx context.Context, token, host, value string, set bool) error {
	api, auth := r.base("cloudflare", "https://api.cloudflare.com/client/v4"), map[string]string{"Authorization": "Bearer " + token}
	type answer struct {
		Success bool `json:"success"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
		Result json.RawMessage `json:"result"`
	}
	do := func(method, at string, in any, out any) error {
		var x answer
		code, err := r.call(ctx, method, at, auth, in, &x)
		if err != nil {
			return err
		}
		if !x.Success {
			if len(x.Errors) > 0 {
				return fmt.Errorf("Cloudflare: %s", x.Errors[0].Message)
			}
			return fmt.Errorf("Cloudflare answered %d", code)
		}
		if out != nil {
			return json.Unmarshal(x.Result, out)
		}
		return nil
	}
	var zone string
	labels := strings.Split(host, ".")
	for i := 0; i < len(labels)-1 && zone == ""; i++ {
		var z []struct{ ID string }
		if err := do("GET", api+"/zones?name="+url.QueryEscape(strings.Join(labels[i:], ".")), nil, &z); err != nil {
			return err
		}
		if len(z) > 0 {
			zone = z[0].ID
		}
	}
	if zone == "" {
		return errors.New("Cloudflare has no zone for this name that the token may change")
	}
	name := "_acme-challenge." + host
	if set {
		return do("POST", api+"/zones/"+zone+"/dns_records", map[string]any{"type": "TXT", "name": name, "content": value, "ttl": 60}, nil)
	}
	var rs []struct {
		ID      string `json:"id"`
		Content string `json:"content"`
	}
	if err := do("GET", api+"/zones/"+zone+"/dns_records?type=TXT&name="+url.QueryEscape(name), nil, &rs); err != nil {
		return err
	}
	for _, x := range rs {
		if strings.Trim(x.Content, `"`) == value {
			if err := do("DELETE", api+"/zones/"+zone+"/dns_records/"+x.ID, nil, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// duckdns has one TXT record for each name, which also counts for the names below it.
func (r *Records) duckdns(ctx context.Context, token, host, value string, set bool) error {
	labels := strings.Split(strings.TrimSuffix(host, ".duckdns.org"), ".")
	v := url.Values{"domains": {labels[len(labels)-1]}, "token": {token}, "txt": {value}, "verbose": {"true"}}
	if !set {
		v.Set("clear", "true")
	}
	q, err := http.NewRequestWithContext(ctx, "GET", r.base("duckdns", "https://www.duckdns.org/update")+"?"+v.Encode(), nil)
	if err != nil {
		return err
	}
	a, err := r.client().Do(q)
	if err != nil {
		return errors.New("DuckDNS can't be reached") // the address has the token
	}
	defer a.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(a.Body, 4096))
	if !strings.HasPrefix(string(b), "OK") {
		return errors.New("DuckDNS doesn't accept the token for this name")
	}
	return nil
}

// desec keeps records by the domain that is registered there, and the part before it.
func (r *Records) desec(ctx context.Context, token, host, value string, set bool) error {
	api, auth := r.base("desec", "https://desec.io/api/v1"), map[string]string{"Authorization": "Token " + token}
	labels := strings.Split(host, ".")
	domain, sub := "", ""
	for i := 0; i < len(labels)-1 && domain == ""; i++ {
		d := strings.Join(labels[i:], ".")
		code, err := r.call(ctx, "GET", api+"/domains/"+url.PathEscape(d)+"/", auth, nil, nil)
		if err != nil {
			return err
		}
		switch code {
		case http.StatusOK:
			domain, sub = d, strings.Join(append(slices.Clone(labels[:i]), ""), ".")
		case http.StatusUnauthorized, http.StatusForbidden:
			return errors.New("deSEC doesn't accept the token")
		}
	}
	if domain == "" {
		return errors.New("deSEC has no domain for this name")
	}
	records := []string{}
	if set {
		records = []string{`"` + value + `"`}
	}
	sub = strings.TrimSuffix("_acme-challenge."+sub, ".")
	// deSEC wants at least an hour.
	code, err := r.call(ctx, "PUT", api+"/domains/"+url.PathEscape(domain)+"/rrsets/", auth, []map[string]any{{"subname": sub, "type": "TXT", "ttl": 3600, "records": records}}, nil)
	if err != nil {
		return err
	}
	if code >= 300 {
		return fmt.Errorf("deSEC answered %d", code)
	}
	return nil
}

// Resolvers are asked whether the record can be seen, before the authority is asked to look.
var Resolvers = []string{"1.1.1.1:53", "8.8.8.8:53"}

// waitTXT waits until the record can be seen from the internet, up to five minutes.
func waitTXT(ctx context.Context, name, value string) error {
	end := time.Now().Add(5 * time.Minute)
	for {
		seen := 0
		for _, at := range Resolvers {
			r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, at)
			}}
			c, stop := context.WithTimeout(ctx, 10*time.Second)
			l, _ := r.LookupTXT(c, name)
			stop()
			if slices.Contains(l, value) {
				seen++
			}
		}
		if seen == len(Resolvers) {
			return nil
		}
		if time.Now().After(end) {
			return fmt.Errorf("the record %s can't be seen on the internet after five minutes", name)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Second):
		}
	}
}
