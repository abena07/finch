package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"strings"
)

// Fake is a deterministic stand-in for a model. It "mutates" a parser by adding
// one prepared gene, so its output is safe to run locally.
type Fake struct{}

type gene struct{ name, body string }

// Each gene wraps the parse function defined so far.
var genes = []gene{
	{"rwf", `    m = re.search(r"([\d,]+) RWF", text)
    if m:
        out.update(is_transaction=True, currency="RWF", amount=float(m.group(1).replace(",", "")))
        out["direction"] = "debit"
`},
	{"eur", `    m = re.search(r"EUR ([\d,]+\.\d\d)", text)
    if m:
        out.update(is_transaction=True, currency="EUR", amount=float(m.group(1).replace(",", "")), direction="debit")
`},
	{"dates", `    months = "jan feb mar apr may jun jul aug sep oct nov dec".split()
    m = re.search(r"(\d{4})-(\d\d)-(\d\d)", text)
    if m:
        out["date"] = m.group(0)
    m = re.search(r"\b(\d{1,2})/(\d{1,2})/(\d\d)\b", text)
    if m:
        out["date"] = "20%s-%02d-%02d" % (m.group(3), int(m.group(2)), int(m.group(1)))
    m = re.search(r"\b(\d{1,2})[- ]([A-Za-z]{3})[- ](\d{4})", text)
    if m and m.group(2).lower() in months:
        out["date"] = "%s-%02d-%02d" % (m.group(3), months.index(m.group(2).lower()) + 1, int(m.group(1)))
    m = re.search(r"\b([A-Za-z]{3}) (\d{1,2}), (\d{4})", text)
    if m and m.group(1).lower() in months:
        out["date"] = "%s-%02d-%02d" % (m.group(3), months.index(m.group(1).lower()) + 1, int(m.group(2)))
`},
	{"balance", `    m = re.search(r"(?i)(?:balance|avail bal)(?: is)? ?:? ?(?:GHS|Ksh|NGN|£|\$)? ?([\d,]+(?:\.\d+)?)", text)
    if m:
        out["balance_after"] = float(m.group(1).replace(",", ""))
`},
	{"account", `    m = re.search(r"(?:Acct: \*+|ending(?: in)? |RWF transferred to .+? from \d*?)(\d{4})\b", text)
    if m:
        out["account"] = m.group(1)
`},
	{"credit", `    if re.search(r"received|paid you|credited|Refund|bank deposit| CR\n|Give Ksh|Cash In", text):
        out["direction"] = "credit"
`},
	{"reject", `    if re.search(r"(?i)\bcode\b|one.time|otp|passcode|\bPIN\b|^failed|failed at|transaction failed|loan|bonus|reminder|win GHS|enjoy 1gb|maintenance|switch a friend|alert you|account balance was|inactive", text) and not re.search(r"(?i)^acct|current balance", text):
        out = dict.fromkeys(out)
        out["is_transaction"] = False
`},
	{"names", `    for p in (
        r"(?:sent|paid|payment of [\d,]+ RWF|transferred|GHS [\d,.]+) to (.+?)(?: for account| 0[\d*]{9}| \d{5} has| with token| \(|\. Current|\. on| on \d| has been)",
        r"(?:received|GHS [\d,.]+).* from (.+?)(?:\. Current| 0[\d*]{9}| 0{6}| \()",
        r"(?:TRF (?:TO|FROM)|PURCHASE AT|ATM WDL|REVERSAL FROM|SALARY FROM) (.+)",
        r"(?:spent .*? at|made at|[\d.]+ at|Withdraw.*?at) (.+?) on \w",
        r"^(.+?) paid you", r"You sent \S+ to (.+?) on", r"Direct Debit: \S+ to (.+?) was", r"Refund: (.+?) returned",
        r"Refund posted: (.+?) credited", r"from 0{6} - (.+?) New", r"cash to (.+?) New", r"RWF by (.+?) on your",
    ):
        m = re.search(p, text)
        if m:
            out["counterparty"] = m.group(1)
            break
`},
	{"broken", "    raise ValueError(\"harmful mutation\")\n"},
}

func (Fake) Complete(_ context.Context, r Request) (Response, error) {
	res := Response{Model: "fake", InTokens: len(r.Prompt) / 4}
	if r.Kind == "decide" {
		action := "continue"
		if strings.Contains(r.Prompt, "without improvement: 3") {
			action = "stop"
		}
		res.Text = `{"action":"` + action + `","reason":"prepared reply","journal":"The population changed a little today. The fitter survived."}`
	} else if r.Kind == "notify" {
		res.Text = "a familiar visitor returned to the account."
	} else if r.Kind == "relearn" {
		res.Text = `{"decision":"wait","reason":"the fake naturalist always waits for more texts."}`
	} else if r.Kind == "link" {
		res.Text = "finch opened the link safely and the rules above say what it found."
	} else if r.Kind == "note" {
		res.Text = "The month was observed from a quiet hide. The figures above are the whole of what was seen."
	} else if r.Kind == "label" {
		var out []string
		for _, line := range strings.Split(between(r.Prompt, "<alerts>\n", "\n</alerts>"), "\n") {
			var a struct{ Alert int64 }
			if json.Unmarshal([]byte(line), &a) == nil {
				out = append(out, fmt.Sprintf(`{"alert":%d,"expected":{"is_transaction":false}}`, a.Alert))
			}
		}
		res.Text = "[" + strings.Join(out, ",") + "]"
	} else {
		code := between(r.Prompt, "<parser>\n", "\n</parser>")
		h := fnv.New32a()
		h.Write([]byte(r.Prompt))
		start := int(h.Sum32() % uint32(len(genes)))
		for i := range genes {
			g := genes[(start+i)%len(genes)]
			if strings.Contains(code, "# gene: "+g.name+"\n") {
				continue
			}
			block := "# gene: " + g.name + "\n_before_" + g.name + " = parse\n\n\ndef parse(text):\n    out = _before_" + g.name + "(text)\n" + g.body + "    return out\n\n\n"
			code = strings.Replace(code, "if __name__ ==", block+"if __name__ ==", 1)
			break
		}
		res.Text = "```python\n" + code + "\n```"
	}
	res.OutTokens = len(res.Text) / 4
	return res, nil
}

func between(s, a, b string) string {
	_, s, _ = strings.Cut(s, a)
	s, _, _ = strings.Cut(s, b)
	return s
}
