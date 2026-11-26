// Package links checks links found in texts: the scout opens each one in a
// throwaway browser, rules decide the verdict, and claude only explains it.
package links

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"

	"github.com/abena07/finch/internal/scout"
)

const (
	Scam    = "scam"
	Careful = "careful"
	Fine    = "fine"
)

var linkPattern = regexp.MustCompile(`(?i)\b(?:https?://|www\.)[^\s<>"']+|\b(?:[a-z0-9-]+\.)+(?:com|net|org|gh|io|co|ly|me|info|xyz|top|site|online|link|app|live|shop|click|ng|ke)(?:/[^\s<>"']*)?`)

// Find returns up to max links in a text, without trailing punctuation.
func Find(text string, max int) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range linkPattern.FindAllString(text, -1) {
		m = strings.TrimRight(m, ".,;:!?)]}'\"")
		if len(m) < 4 || len(m) > 500 || seen[strings.ToLower(m)] {
			continue
		}
		seen[strings.ToLower(m)] = true
		if out = append(out, m); len(out) == max {
			break
		}
	}
	return out
}

var shorteners = map[string]bool{"bit.ly": true, "tinyurl.com": true, "t.co": true, "cutt.ly": true, "is.gd": true, "rb.gy": true,
	"shorturl.at": true, "ow.ly": true, "tiny.cc": true, "s.id": true, "rebrand.ly": true, "t.ly": true, "goo.gl": true}

var risky = regexp.MustCompile(`(?i)\.(apk|exe|msi|dmg|scr|bat|jar|vbs|ps1|zip|rar)$`)

func host(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

// Decide turns what the page did into a verdict and plain reasons. It never
// reads the page's words as instructions, and claude cannot change it.
func Decide(v *scout.Visit) (verdict string, reasons []string) {
	verdict = Fine
	worse := func(to string, why string) {
		if to == Scam || verdict == Fine {
			verdict = to
		}
		reasons = append(reasons, why)
	}
	final := host(v.FinalURL)
	if final == "" && len(v.Hops) > 0 {
		final = host(v.Hops[len(v.Hops)-1])
	}
	if v.Download != "" {
		if risky.MatchString(v.Download) {
			worse(Scam, fmt.Sprintf("it tries to download an app or file (%s) onto your phone", v.Download))
		} else {
			worse(Careful, fmt.Sprintf("it tries to download a file (%s)", v.Download))
		}
	}
	if len(v.AsksFor) > 0 {
		worse(Scam, fmt.Sprintf("it asks for your %s on %s. banks and mobile money never ask for this through a link in a text", strings.Join(v.AsksFor, ", "), orUnknown(final)))
	}
	first := host(v.URL)
	for _, h := range append([]string{v.URL}, v.Hops...) {
		if shorteners[host(h)] {
			worse(Careful, "it uses a link shortener, which hides where it really goes")
			break
		}
	}
	if first != "" && final != "" && first != final && !strings.HasSuffix(final, "."+first) && !strings.HasSuffix(first, "."+final) {
		worse(Careful, fmt.Sprintf("it sends you on to a different site: %s", final))
	}
	if net.ParseIP(final) != nil {
		worse(Careful, "it goes to a bare number address instead of a named site")
	}
	if strings.Contains(final, "xn--") {
		worse(Careful, "its address uses look-alike letters")
	}
	if v.Error != "" && v.Download == "" {
		worse(Careful, "finch couldn't open it, so it can't say what it does. don't enter anything if it opens later")
	}
	if verdict == Fine {
		reasons = append(reasons, "it opened a normal page that asks for nothing. still, only use links you expected")
	}
	return verdict, reasons
}

func orUnknown(h string) string {
	if h == "" {
		return "an unknown site"
	}
	return h
}
