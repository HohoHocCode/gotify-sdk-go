package gotify

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Options configures a Client. Set the credentials the calls you make need.
type Options struct {
	// AppToken is an application token, used by SendMessage.
	AppToken string
	// ClientToken is a client token, used for everything else, including Stream.
	ClientToken string
	// Username and Password set Basic auth. It is used where no client token is
	// set, and first for calls that need an elevated session, since Basic auth
	// always counts as elevated. It is also how you create your first client token.
	Username string
	Password string
	// HTTPClient defaults to a client with no timeout. Its Timeout applies to API
	// calls only; Stream uses a copy without it. Its CheckRedirect still runs,
	// after the client's own check that keeps requests on the server's origin.
	HTTPClient *http.Client
	// Header is added to every request, including the Stream handshake. Use it
	// for an auth proxy in front of Gotify (Cloudflare Access, for example).
	Header http.Header
	// UserAgent defaults to "gotify-sdk-go".
	UserAgent string
}

// Client calls a Gotify server. It is safe for concurrent use.
type Client struct {
	base        *url.URL
	baseURL     string
	appToken    string
	clientToken string
	basic       string
	header      http.Header
	userAgent   string
	hc          *http.Client
	streamHC    *http.Client
}

// New returns a client for the Gotify server at baseURL, for example
// "https://push.example.com" or "https://example.com/gotify" behind a proxy.
func New(baseURL string, opts Options) (*Client, error) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return nil, errors.New("gotify: base URL is not a valid URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("gotify: base URL must be http or https, got %q", u.Scheme)
	}
	if u.Host == "" {
		return nil, errors.New("gotify: base URL has no host")
	}
	if u.User != nil {
		return nil, errors.New("gotify: base URL must not contain a user name or password; use Options.Username and Password")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("gotify: base URL must not have a query or fragment")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	c := &Client{
		base:        u,
		baseURL:     u.String(),
		appToken:    opts.AppToken,
		clientToken: opts.ClientToken,
		header:      opts.Header.Clone(),
		userAgent:   opts.UserAgent,
	}
	if c.userAgent == "" {
		c.userAgent = "gotify-sdk-go"
	}
	if opts.Username != "" || opts.Password != "" {
		if opts.Username == "" || strings.Contains(opts.Username, ":") {
			return nil, errors.New(`gotify: Username must be non-empty and must not contain ":"`)
		}
		c.basic = "Basic " + base64.StdEncoding.EncodeToString([]byte(opts.Username+":"+opts.Password))
	}
	src := opts.HTTPClient
	if src == nil {
		src = &http.Client{}
	}
	hc := *src
	userCheck := src.CheckRedirect
	hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := checkRedirect(req, via); err != nil {
			return err
		}
		if userCheck != nil {
			return userCheck(req, via)
		}
		return nil
	}
	c.hc = &hc
	shc := hc
	shc.Timeout = 0
	c.streamHC = &shc
	return c, nil
}

// BaseURL returns the normalized base URL, without a trailing slash.
func (c *Client) BaseURL() string { return c.baseURL }

const maxRedirects = 5

func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > maxRedirects {
		return fmt.Errorf("gotify: stopped after %d redirects", maxRedirects)
	}
	from := via[0].URL
	to := req.URL
	if to.User != nil {
		return errors.New("gotify: redirect Location carries a user name or password")
	}
	if req.Method != via[0].Method {
		return fmt.Errorf("gotify: the server redirected %s %s to a %s; use the final URL as the base URL", via[0].Method, from.Path, req.Method)
	}
	if !sameOrigin(from, to) {
		if from.Scheme == "http" && to.Scheme == "https" && from.Hostname() == to.Hostname() {
			return fmt.Errorf("gotify: the server redirects to https (https://%s); use that as the base URL", to.Host)
		}
		return fmt.Errorf("gotify: refusing redirect to another origin (%s://%s)", to.Scheme, to.Host)
	}
	return nil
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(hostPort(a), hostPort(b))
}

func hostPort(u *url.URL) string {
	p := u.Port()
	if p == "" {
		switch strings.ToLower(u.Scheme) {
		case "https", "wss":
			p = "443"
		default:
			p = "80"
		}
	}
	return strings.ToLower(u.Hostname()) + ":" + p
}

// AuthMode says which credential a request sends.
type AuthMode int

const (
	// AuthClient sends the client token, else Basic auth.
	AuthClient AuthMode = iota
	// AuthElevated sends Basic auth first, else the client token. For routes
	// that need an elevated session on Gotify 3.
	AuthElevated
	// AuthNone sends no credential.
	AuthNone
	// AuthApp sends the app token, else the client token, else Basic auth.
	AuthApp
)

func (c *Client) setAuth(h http.Header, a AuthMode) error {
	switch a {
	case AuthNone:
		return nil
	case AuthApp:
		switch {
		case c.appToken != "":
			h.Set("X-Gotify-Key", c.appToken)
		case c.clientToken != "":
			h.Set("X-Gotify-Key", c.clientToken)
		case c.basic != "":
			h.Set("Authorization", c.basic)
		default:
			return errors.New("gotify: sending needs an AppToken (or a ClientToken or Basic auth with AppID)")
		}
	case AuthClient:
		switch {
		case c.clientToken != "":
			h.Set("X-Gotify-Key", c.clientToken)
		case c.basic != "":
			h.Set("Authorization", c.basic)
		default:
			return errors.New("gotify: this call needs a ClientToken or Basic auth")
		}
	case AuthElevated:
		switch {
		case c.basic != "":
			h.Set("Authorization", c.basic)
		case c.clientToken != "":
			h.Set("X-Gotify-Key", c.clientToken)
		default:
			return errors.New("gotify: this call needs Basic auth or an elevated ClientToken")
		}
	default:
		return fmt.Errorf("gotify: unknown AuthMode %d", a)
	}
	return nil
}

func (c *Client) url(path string, q url.Values) string {
	s := c.baseURL + path
	if len(q) > 0 {
		s += "?" + q.Encode()
	}
	return s
}

func (c *Client) newRequest(ctx context.Context, method, path string, q url.Values, body io.Reader, contentType string, a AuthMode) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.url(path, q), body)
	if err != nil {
		return nil, err
	}
	for k, v := range c.header {
		req.Header[k] = append([]string(nil), v...)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if err := c.setAuth(req.Header, a); err != nil {
		return nil, err
	}
	return req, nil
}

// maxBody caps how much of a response is read.
const maxBody = 64 << 20

// send runs a request. ok lists extra statuses returned as success.
func (c *Client) send(ctx context.Context, method, path string, q url.Values, body io.Reader, contentType string, a AuthMode, ok ...int) (int, []byte, error) {
	req, err := c.newRequest(ctx, method, path, q, body, contentType, a)
	if err != nil {
		return 0, nil, err
	}
	res, err := c.hc.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil {
		return res.StatusCode, nil, err
	}
	if len(data) > maxBody {
		return res.StatusCode, nil, fmt.Errorf("gotify: %s %s: response larger than %d bytes", method, path, maxBody)
	}
	if res.StatusCode/100 == 2 {
		return res.StatusCode, data, nil
	}
	for _, s := range ok {
		if res.StatusCode == s {
			return res.StatusCode, data, nil
		}
	}
	if res.StatusCode/100 == 3 {
		// A redirect without a usable Location.
		return res.StatusCode, nil, fmt.Errorf("gotify: %s %s: unexpected redirect %d", method, path, res.StatusCode)
	}
	return res.StatusCode, nil, newError(res.StatusCode, method, path, data)
}

// do sends in (as JSON when not nil) and decodes the answer into out (when not nil).
func (c *Client) do(ctx context.Context, method, path string, q url.Values, in, out any, a AuthMode, ok ...int) error {
	var body io.Reader
	ct := ""
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
		ct = "application/json"
	}
	_, data, err := c.send(ctx, method, path, q, body, ct, a, ok...)
	if err != nil {
		return err
	}
	if out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("gotify: %s %s: response is not the expected JSON: %w", method, path, err)
	}
	return nil
}

// Do sends a request to any API path, for endpoints this package doesn't wrap.
// in is sent as JSON when not nil; the answer is decoded into out when out is
// not nil and the body isn't empty. path must start with "/".
func (c *Client) Do(ctx context.Context, method, path string, query url.Values, in, out any, auth AuthMode) error {
	if !strings.HasPrefix(path, "/") {
		return errors.New("gotify: path must start with /")
	}
	return c.do(ctx, method, path, query, in, out, auth)
}

func idPath(format string, ids ...int64) (string, error) {
	args := make([]any, len(ids))
	for i, id := range ids {
		if id < 1 {
			return "", fmt.Errorf("gotify: invalid id %d", id)
		}
		args[i] = strconv.FormatInt(id, 10)
	}
	return fmt.Sprintf(format, args...), nil
}
