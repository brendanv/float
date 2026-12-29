package webui

import (
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"
)

func TestContentSecurityPolicy(t *testing.T) {
	const inline = `(function(){var t=1;})()`
	sum := sha256.Sum256([]byte(inline))
	hash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	index := `<!doctype html><html><head>
<script>` + inline + `</script>
<script type="module" crossorigin src="/assets/index-abc.js"></script>
<script>   </script>
</head><body></body></html>`

	csp := ContentSecurityPolicy([]byte(index))
	scriptSrc := directive(t, csp, "script-src")
	if !strings.Contains(scriptSrc, hash) {
		t.Errorf("script-src = %q, want the inline script's hash %s", scriptSrc, hash)
	}
	if got := strings.Count(scriptSrc, "'sha256-"); got != 1 {
		t.Errorf("script-src = %q has %d hashes, want 1 (src scripts and blank ones need none)", scriptSrc, got)
	}
	if strings.Contains(scriptSrc, "unsafe-inline") || strings.Contains(scriptSrc, "unsafe-eval") {
		t.Errorf("script-src = %q must not allow unsafe-inline or unsafe-eval", scriptSrc)
	}
	for name, want := range map[string]string{
		"default-src":     "'self'",
		"frame-ancestors": "'none'",
		"base-uri":        "'self'",
		"form-action":     "'self'",
		"object-src":      "'self' blob:",
	} {
		if got := directive(t, csp, name); got != name+" "+want {
			t.Errorf("%s = %q, want %q", name, got, name+" "+want)
		}
	}

	// The PDF viewer's <object> loads its blob as a frame.
	if got := directive(t, csp, "frame-src"); !strings.Contains(got, " blob: ") {
		t.Errorf("frame-src = %q, want blob: for the PDF viewer", got)
	}

	// WebKit's PDF viewer fetches the blob.
	if got := directive(t, csp, "connect-src"); !strings.Contains(got, " blob: ") {
		t.Errorf("connect-src = %q, want blob: for the PDF viewer", got)
	}

	// A page with no inline script gets no hashes; any other change to the
	// script changes the hash.
	if got := directive(t, ContentSecurityPolicy([]byte("<html></html>")), "script-src"); strings.Contains(got, "sha256") {
		t.Errorf("script-src = %q, want no hashes", got)
	}
	other := ContentSecurityPolicy([]byte("<script>" + inline + ";</script>"))
	if strings.Contains(other, hash) {
		t.Errorf("a different script reused the hash")
	}
}

func directive(t *testing.T, csp, name string) string {
	t.Helper()
	for _, d := range strings.Split(csp, "; ") {
		if d == name || strings.HasPrefix(d, name+" ") {
			return d
		}
	}
	t.Fatalf("CSP %q has no %s directive", csp, name)
	return ""
}
