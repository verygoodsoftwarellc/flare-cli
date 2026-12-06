package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/verygoodsoftwarellc/flare-cli/internal/version"
)

type Client struct {
	BaseURL    string
	Token      string
	HTTPClient *http.Client
	Verbose    bool
	ErrWriter  io.Writer
	// AuthHint is appended to 401 errors (an expired or revoked token) so
	// they say how to sign in again.
	AuthHint string
	// ScopeHint is appended to 403 errors, which name a scope the token
	// lacks, such as traces:read on a token from before it existed.
	ScopeHint string
}

type APIError struct {
	Status     int
	Title      string `json:"title"`
	Detail     string `json:"detail"`
	RequestID  string `json:"request_id"`
	RetryAfter string
	Hint       string `json:"-"`
}

func (err *APIError) Error() string {
	detail := err.Detail
	if detail == "" {
		detail = http.StatusText(err.Status)
	}
	if err.Status == http.StatusTooManyRequests && err.RetryAfter != "" {
		if strings.Trim(err.RetryAfter, "0123456789") == "" {
			detail += "; retry in " + err.RetryAfter + "s"
		} else if retryAt, parseErr := http.ParseTime(err.RetryAfter); parseErr == nil {
			detail += "; retry after " + retryAt.UTC().Format(http.TimeFormat)
		}
	}
	if err.Hint != "" {
		detail += " " + err.Hint
	}
	if err.RequestID != "" {
		detail += " (request " + err.RequestID + ")"
	}
	return detail
}

// MissingScope reports a scope refusal. The API's problem response describes
// missing scopes in its detail, without a separate scope field.
func (err *APIError) MissingScope() bool {
	detail := strings.ToLower(strings.TrimSpace(err.Detail))
	return err.Status == http.StatusForbidden &&
		strings.HasPrefix(detail, "this token requires the ") && strings.HasSuffix(detail, " scope.")
}

// ReadError builds an APIError from a failed response, using its problem JSON
// when it has any.
func ReadError(response *http.Response) *APIError {
	return problem(response.StatusCode, response.Header, response.Body)
}

// maxProblem caps how much of an error body is read for its problem JSON.
const maxProblem = 1 << 20

// problem is the APIError for a status, filled from the body's problem JSON
// when it has any.
func problem(status int, header http.Header, body io.Reader) *APIError {
	apiError := &APIError{Status: status, RetryAfter: header.Get("Retry-After")}
	_ = json.NewDecoder(io.LimitReader(body, maxProblem)).Decode(apiError)
	return apiError
}

func New(baseURL, token string) *Client {
	return &Client{
		BaseURL:    strings.TrimRight(baseURL, "/"),
		Token:      token,
		HTTPClient: &http.Client{Timeout: 30 * time.Second, CheckRedirect: sameOrigin},
		ErrWriter:  io.Discard,
	}
}

// sameOrigin follows a redirect only to the scheme and host the request
// started on, so the token and any request body never leave the server.
func sameOrigin(request *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	first := via[0].URL
	if request.URL.Scheme != first.Scheme || request.URL.Host != first.Host {
		return fmt.Errorf("refusing a redirect from %s to another server", first.Host)
	}
	return nil
}

// maxBody caps how much of a response is read: far more than any Flare
// endpoint returns, so hitting it means something is wrong.
const maxBody = 10 << 20

// Response is a response as the server sent it, whatever its status.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

// OK reports a 2xx status.
func (response *Response) OK() bool {
	return response.Status >= 200 && response.Status < 300
}

// Send makes an authenticated request and returns the response whatever its
// status. A non-nil body is sent as JSON; header adds to or replaces the
// default headers.
func (client *Client) Send(ctx context.Context, method, path string, query url.Values, body io.Reader, header http.Header) (*Response, error) {
	requestURL := client.BaseURL + path
	if encoded := query.Encode(); encoded != "" {
		requestURL += "?" + encoded
	}
	request, err := http.NewRequestWithContext(ctx, method, requestURL, body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+client.Token)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "flare-cli/"+version.Current())
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	for name, values := range header {
		request.Header[http.CanonicalHeaderKey(name)] = values
	}

	response, err := client.HTTPClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request Flare: %w", err)
	}
	defer response.Body.Close()
	if client.Verbose {
		fmt.Fprintf(client.ErrWriter, "rate-limit: %s policy=%s request=%s\n", response.Header.Get("RateLimit"), response.Header.Get("RateLimit-Policy"), response.Header.Get("X-Request-ID"))
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	if err != nil {
		return nil, fmt.Errorf("read Flare response: %w", err)
	}
	if len(data) > maxBody {
		return nil, fmt.Errorf("Flare response is larger than %d MB", maxBody>>20)
	}
	return &Response{Status: response.StatusCode, Header: response.Header, Body: data}, nil
}

// Do makes a request and returns the body of a 2xx response. body, when not
// nil, is encoded as JSON. Any other status is an *APIError carrying the
// matching sign-in or scope hint.
func (client *Client) Do(ctx context.Context, method, path string, query url.Values, body any) ([]byte, error) {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(encoded)
	}
	response, err := client.Send(ctx, method, path, query, reader, nil)
	if err != nil {
		return nil, err
	}
	if !response.OK() {
		return nil, client.Error(response)
	}
	return response.Body, nil
}

// Error is the APIError for a failed response, with the hint that says how
// to fix it: sign in again on a 401, or get a token with the scope a 403
// names. Other 403s, such as lacking permission to manage a project's
// environments, aren't about the token, so they get no hint.
func (client *Client) Error(response *Response) *APIError {
	apiError := problem(response.Status, response.Header, bytes.NewReader(response.Body))
	switch {
	case response.Status == http.StatusUnauthorized:
		apiError.Hint = client.AuthHint
	case response.Status == http.StatusForbidden && strings.Contains(apiError.Detail, " scope"):
		apiError.Hint = client.ScopeHint
	}
	return apiError
}

func (client *Client) Get(ctx context.Context, path string, query url.Values, output any) error {
	body, err := client.Do(ctx, http.MethodGet, path, query, nil)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, output); err != nil {
		return fmt.Errorf("decode Flare response: %w", err)
	}
	return nil
}

func AddInt(query url.Values, key string, value int64) {
	if value != 0 {
		query.Set(key, strconv.FormatInt(value, 10))
	}
}
