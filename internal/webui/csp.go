package webui

import (
	"crypto/sha256"
	"encoding/base64"
	"regexp"
	"strings"
)

// inlineScript matches a <script> element without a src attribute; group 1 is
// its attributes, group 2 its text.
var inlineScript = regexp.MustCompile(`(?is)<script(\s[^>]*)?>(.*?)</script>`)

var srcAttr = regexp.MustCompile(`(?i)(^|\s)src\s*=`)

// ContentSecurityPolicy returns the Content-Security-Policy for the web UI.
// Scripts, styles, fonts, images and requests may come from floatd itself;
// the only inline scripts allowed are those in indexHTML, by hash (the theme
// bootstrap in index.html), so an injected <script> or handler never runs.
//
// What each directive is for:
//   - object-src, frame-src and img-src allow blob: so the document viewer can
//     show a PDF (an <object> whose blob is loaded as a frame) and an image
//     from an object URL. Text files are rendered as text, never through a
//     blob.
//   - connect-src allows blob: because WebKit's PDF viewer fetches the
//     object's blob URL; a blob URL never leaves the browser.
//   - style-src allows inline styles: component libraries (sonner, vaul)
//     inject <style> elements.
//   - the Stripe origins are for Stripe.js and the Financial Connections modal
//     (Connections page); nothing else leaves the origin.
//   - frame-ancestors, base-uri and form-action close framing, <base> hijacks
//     and form posts to other sites.
func ContentSecurityPolicy(indexHTML []byte) string {
	script := []string{"'self'"}
	for _, m := range inlineScript.FindAllSubmatch(indexHTML, -1) {
		if srcAttr.Match(m[1]) || len(strings.TrimSpace(string(m[2]))) == 0 {
			continue
		}
		sum := sha256.Sum256(m[2])
		script = append(script, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
	}
	script = append(script, "https://js.stripe.com", "https://*.js.stripe.com")

	directives := []string{
		"default-src 'self'",
		"script-src " + strings.Join(script, " "),
		"style-src 'self' 'unsafe-inline'",
		"img-src 'self' data: blob: https://*.stripe.com https://*.stripecdn.com",
		"font-src 'self' data:",
		"connect-src 'self' blob: https://api.stripe.com https://*.stripe.com https://*.stripe.network",
		"object-src 'self' blob:",
		"frame-src blob: https://js.stripe.com https://*.js.stripe.com https://hooks.stripe.com",
		"worker-src 'self'",
		"manifest-src 'self'",
		"base-uri 'self'",
		"form-action 'self'",
		"frame-ancestors 'none'",
	}
	return strings.Join(directives, "; ")
}
