package wallapop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	apiBase   = "https://api.wallapop.com/api/v3"
	searchURL = apiBase + "/search"
	userAgent = "Mozilla/5.0 (X11; Linux x86_64; rv:120.0) Gecko/20100101 Firefox/120.0"

	// minRequestGap is the smallest spacing between two Wallapop requests.
	// Polling every search back-to-back (each up to maxPages requests) reads as
	// a burst and invites an HTTP 403, so all requests funnel through one pacer.
	minRequestGap = 700 * time.Millisecond

	// maxAttempts counts the first try plus retries for a throttled request.
	maxAttempts = 4

	// backoffBase is the first retry delay; it doubles per attempt.
	backoffBase = time.Second
)

// StatusError is returned when Wallapop answers with a non-200 status. Its API
// sits behind CloudFront, so this carries enough edge diagnostics to tell an
// IP/WAF block apart from a genuine API error: both surface as a bare HTTP 403.
type StatusError struct {
	Code int
	URL  string

	// Edge diagnostics, from the response headers.
	Server string // "CloudFront" when the edge answered, otherwise the origin's
	XCache string // e.g. "Error from cloudfront" / "Miss from cloudfront"
	CFPop  string // edge location that served the block, e.g. "LIS50-P2"
	CFID   string // X-Amz-Cf-Id, the reference to quote to Wallapop/AWS support

	// Reason is the human-readable line lifted from the CloudFront error page,
	// e.g. "Request blocked." or a geo-restriction message.
	Reason string

	retryAfter time.Duration // from the Retry-After header, if any
}

// EdgeBlocked reports whether CloudFront rejected the request itself, so it
// never reached Wallapop. Those are the blocks driven by source IP reputation, rate
// rules, geo restrictions or the client's TLS fingerprint.
func (e *StatusError) EdgeBlocked() bool {
	return strings.EqualFold(e.Server, "CloudFront") || strings.Contains(strings.ToLower(e.XCache), "error from cloudfront")
}

func (e *StatusError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "wallapop returned HTTP %d", e.Code)

	if e.EdgeBlocked() {
		b.WriteString(": blocked by CloudFront at the edge")
		if e.Reason != "" {
			fmt.Fprintf(&b, " (%q)", e.Reason)
		}
		b.WriteString(" — the request never reached Wallapop, so it is not about this search's query or filters")
	} else if e.Server != "" {
		fmt.Fprintf(&b, " from origin (server=%s)", e.Server)
	}

	var meta []string
	if e.CFPop != "" {
		meta = append(meta, "cf-pop="+e.CFPop)
	}
	if e.CFID != "" {
		meta = append(meta, "cf-id="+e.CFID)
	}
	if e.retryAfter > 0 {
		meta = append(meta, "retry-after="+e.retryAfter.String())
	}
	if len(meta) > 0 {
		fmt.Fprintf(&b, " [%s]", strings.Join(meta, " "))
	}
	return b.String()
}

// Hint returns a one-line operator hint for an edge block, or "" when the error
// needs no explaining. It names the likely causes in the order worth checking.
func (e *StatusError) Hint() string {
	if !e.EdgeBlocked() {
		return ""
	}
	tls := "the //go:debug tlssha1=1 TLS-fingerprint workaround is ACTIVE"
	if !tlsSHA1Enabled() {
		tls = "the //go:debug tlssha1=1 TLS-fingerprint workaround is NOT active — a CloudFront WAF that fingerprints TLS may 403 every request"
	}
	return "likely cause: this host's source IP (reputation, rate limits or geo), or the client TLS fingerprint; " + tls +
		". Check whether the same request succeeds from another network, e.g. curl from a different IP"
}

// tlsSHA1Enabled reports whether tlssha1=1 is in effect, via the environment or
// the //go:debug directive baked into the binary.
func tlsSHA1Enabled() bool {
	if v, ok := godebugValue(os.Getenv("GODEBUG"), "tlssha1"); ok {
		return v == "1"
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "DefaultGODEBUG" {
				if v, ok := godebugValue(s.Value, "tlssha1"); ok {
					return v == "1"
				}
			}
		}
	}
	return false
}

// godebugValue pulls one setting out of a comma-separated GODEBUG string.
func godebugValue(godebug, key string) (string, bool) {
	for _, kv := range strings.Split(godebug, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(kv), "=")
		if ok && k == key {
			return v, true
		}
	}
	return "", false
}

// cfReasonRe pulls the explanatory sentence out of a CloudFront error page.
var cfReasonRe = regexp.MustCompile(`(?i)<HR noshade size="1px">\s*([^<\n]+)`)

// parseCFReason extracts the human-readable reason from a CloudFront error body.
func parseCFReason(body []byte) string {
	m := cfReasonRe.FindSubmatch(body)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(string(m[1]))
}

// Throttled reports whether the status looks like rate limiting or bot
// detection rather than a permanent problem with the request itself.
func (e *StatusError) Throttled() bool {
	return e.Code == http.StatusForbidden || e.Code == http.StatusTooManyRequests || e.Code >= 500
}

// Options holds the daemon-wide settings every search shares. Wallapop
// searches are always centred on a point, so location is required.
type Options struct {
	Site       string  // e.g. "https://es.wallapop.com": item links, Origin/Referer
	Language   string  // Accept-Language, e.g. "es-ES"; also the category names' language
	Latitude   float64 // search centre
	Longitude  float64
	DistanceKM int // search radius; 0 = Wallapop's default (no explicit limit)
}

// DefaultOptions centres searches on Madrid on the Spanish site.
func DefaultOptions() Options {
	return Options{
		Site:      "https://es.wallapop.com",
		Language:  "es-ES",
		Latitude:  40.4168,
		Longitude: -3.7038,
	}
}

// Client talks to the Wallapop search API.
type Client struct {
	http *http.Client
	opts Options

	// searchURL and categoriesURL are overridden in tests.
	searchURL     string
	categoriesURL string

	// Tunables, overridden in tests to keep them fast.
	minGap      time.Duration
	backoffBase time.Duration

	mu   sync.Mutex
	last time.Time // when the previous request was issued
}

// NewClient returns a Client for the given options, with a sane default
// timeout. Empty fields fall back to DefaultOptions.
func NewClient(opts Options) *Client {
	def := DefaultOptions()
	if opts.Site == "" {
		opts.Site = def.Site
	}
	opts.Site = strings.TrimRight(opts.Site, "/")
	if opts.Language == "" {
		opts.Language = def.Language
	}
	if opts.Latitude == 0 && opts.Longitude == 0 {
		opts.Latitude, opts.Longitude = def.Latitude, def.Longitude
	}
	return &Client{
		http:          &http.Client{Timeout: 30 * time.Second},
		opts:          opts,
		searchURL:     searchURL,
		categoriesURL: categoriesURL,
		minGap:        minRequestGap,
		backoffBase:   backoffBase,
	}
}

// Options returns the client's effective options.
func (c *Client) Options() Options { return c.opts }

// Search fetches all items matching params, newest first, following the API's
// next_page cursor up to maxPages and deduplicating by item ID (bumped items
// can repeat across pages).
func (c *Client) Search(ctx context.Context, p SearchParams, maxPages int) ([]Item, error) {
	if maxPages < 1 {
		maxPages = 1
	}

	seen := make(map[string]struct{})
	var out []Item

	reqURL := c.buildURL(p)
	for page := 0; page < maxPages; page++ {
		resp, err := c.get(ctx, reqURL)
		if err != nil {
			// Pages already collected are still usable; a mid-pagination
			// failure shouldn't discard them and re-notify later. Say so
			// though, so a partial result is never mistaken for a full one.
			if len(out) > 0 {
				log.Printf("wallapop: page %d of %q failed, continuing with %d item(s) from %d page(s): %v",
					page+1, p.Query, len(out), page, err)
				return out, nil
			}
			return nil, err
		}

		items := resp.items()
		for _, it := range items {
			if it.ID == "" {
				continue
			}
			if _, dup := seen[it.ID]; dup {
				continue
			}
			seen[it.ID] = struct{}{}
			it.URL = c.itemURL(it)
			out = append(out, it)
		}

		// Stop when the API gives no cursor for a further page, or an empty one.
		if resp.Meta.NextPage == "" || len(items) == 0 {
			break
		}
		reqURL = c.nextPageURL(resp.Meta.NextPage)
	}

	return out, nil
}

// itemURL builds the public link for an item on the configured site.
func (c *Client) itemURL(it Item) string {
	slug := it.WebSlug
	if slug == "" {
		slug = it.ID
	}
	return c.opts.Site + "/item/" + url.PathEscape(slug)
}

// pace blocks until at least minRequestGap has passed since the previous
// request, so concurrent callers (poller plus chat commands) share one budget.
func (c *Client) pace(ctx context.Context) error {
	c.mu.Lock()
	wait := time.Until(c.last.Add(c.minGap))
	if wait < 0 {
		wait = 0
	}
	c.last = time.Now().Add(wait)
	c.mu.Unlock()

	if wait == 0 {
		return nil
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c *Client) get(ctx context.Context, reqURL string) (*apiResponse, error) {
	var lastErr error

	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			if err := sleepCtx(ctx, c.backoff(attempt, lastErr)); err != nil {
				return nil, err
			}
		}
		if err := c.pace(ctx); err != nil {
			return nil, err
		}

		out, err := c.doGet(ctx, reqURL)
		if err == nil {
			// Only worth a line if it took retries to get here; a transient
			// block that clears on its own is still useful to know about.
			if attempt > 0 {
				log.Printf("wallapop: recovered after %d attempt(s); previous error: %v", attempt+1, lastErr)
			}
			return out, nil
		}
		lastErr = err

		var se *StatusError
		if !errors.As(err, &se) || !se.Throttled() {
			return nil, err
		}
	}

	return nil, fmt.Errorf("after %d attempts: %w", maxAttempts, lastErr)
}

func (c *Client) doGet(ctx context.Context, reqURL string) (*apiResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	c.setBrowserHeaders(req)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("wallapop request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// Read a slice of the error page so the CloudFront reason can be
		// reported; this also lets the connection be reused.
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return nil, &StatusError{
			Code:       resp.StatusCode,
			URL:        reqURL,
			Server:     resp.Header.Get("Server"),
			XCache:     resp.Header.Get("X-Cache"),
			CFPop:      resp.Header.Get("X-Amz-Cf-Pop"),
			CFID:       resp.Header.Get("X-Amz-Cf-Id"),
			Reason:     parseCFReason(body),
			retryAfter: parseRetryAfter(resp.Header.Get("Retry-After")),
		}
	}

	var out apiResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode wallapop response: %w", err)
	}
	return &out, nil
}

// setBrowserHeaders makes the request look like the web app's own XHR to
// api.wallapop.com. X-DeviceOS: 0 marks the web client; the API expects it.
func (c *Client) setBrowserHeaders(req *http.Request) {
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", acceptLanguage(c.opts.Language))
	req.Header.Set("Referer", c.opts.Site+"/")
	req.Header.Set("Origin", c.opts.Site)
	req.Header.Set("X-DeviceOS", "0")
	req.Header.Set("Sec-Fetch-Dest", "empty")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("Sec-Fetch-Site", "same-site")
	req.Header.Set("Connection", "keep-alive")
}

// acceptLanguage expands "es-ES" into "es-ES,es;q=0.9,en;q=0.8".
func acceptLanguage(lang string) string {
	base, _, _ := strings.Cut(lang, "-")
	if base == lang {
		return lang + ",en;q=0.8"
	}
	return lang + "," + base + ";q=0.9,en;q=0.8"
}

// backoff returns how long to wait before the given attempt (1-based retry
// number), honouring Retry-After when Wallapop sent one.
func (c *Client) backoff(attempt int, err error) time.Duration {
	var se *StatusError
	if errors.As(err, &se) && se.retryAfter > 0 {
		return se.retryAfter
	}
	d := time.Duration(1<<uint(attempt-1)) * c.backoffBase // 1x, 2x, 4x
	return d + time.Duration(rand.Int63n(int64(d/4+1)))
}

func parseRetryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// buildURL constructs the first-page search URL for the given params.
func (c *Client) buildURL(p SearchParams) string {
	q := url.Values{}
	q.Set("source", "search_box")
	q.Set("order_by", "newest")
	q.Set("latitude", strconv.FormatFloat(c.opts.Latitude, 'f', -1, 64))
	q.Set("longitude", strconv.FormatFloat(c.opts.Longitude, 'f', -1, 64))
	if c.opts.DistanceKM > 0 {
		q.Set("distance", strconv.Itoa(c.opts.DistanceKM*1000)) // metres
	}
	if p.Query != "" {
		q.Set("keywords", p.Query)
	}
	if p.MinPrice != nil {
		q.Set("min_sale_price", strconv.Itoa(*p.MinPrice))
	}
	if p.MaxPrice != nil {
		q.Set("max_sale_price", strconv.Itoa(*p.MaxPrice))
	}
	if p.CategoryID != nil {
		q.Set("category_id", strconv.Itoa(*p.CategoryID))
	}
	return c.searchURL + "?" + q.Encode()
}

// nextPageURL builds the URL for a further page. The cursor encodes the whole
// search, so it is the only parameter sent.
func (c *Client) nextPageURL(cursor string) string {
	return c.searchURL + "?" + url.Values{"next_page": {cursor}}.Encode()
}
