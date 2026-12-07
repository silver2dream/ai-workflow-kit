package guard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

// Personal data in what an engine's run writes to GitHub (design.md §9.4,
// "設計（4.4）"). The patterns of outbound.go know a credential and a number
// whose check digit is right; a person's email address, phone number or name
// has no check digit. An agent that read the project's files while it worked
// may copy one into a pull request's description or a comment, where nobody
// reads it before it is out, and what is out is not taken back.
//
// Two layers look for them, the rules before the model: an address or a
// number that is plainly written as one is known by its shape, and what no
// shape tells (a name, a street, a number written loosely) is read for by a
// reader (Examiner), where the project has one.
//
// What they find is masked and the rest is sent: neither layer is sure. A
// rule cannot tell a private address from a public one, and a model does
// not read the same way twice. A text held back stops its lane for a person
// each time either is wrong; a masked word costs a word. A credential still
// stops the text: that is sure, and says something else went wrong.

// PersonalVersion names these checks in every verdict they give: the kind of
// thing found follows it.
const PersonalVersion = "personal-data/1"

// The kinds of personal data. The rules know the first two; a reader may
// name any.
const (
	PersonalEmail   = "email"
	PersonalPhone   = "phone"
	PersonalName    = "name"
	PersonalAddress = "address"
	PersonalID      = "id"
	PersonalOther   = "other"
)

// PersonalKinds are the kinds a reader may name.
var PersonalKinds = []string{PersonalName, PersonalEmail, PersonalPhone, PersonalAddress, PersonalID, PersonalOther}

// Mask is what a masked part of a text is replaced with.
func Mask(kind string) string { return "[REDACTED:" + kind + "]" }

var emailPattern = regexp.MustCompile(`[A-Za-z0-9][A-Za-z0-9._%+-]*@(?:[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?\.)+[A-Za-z]{2,24}`)

// trailer is the start of a line of a commit's trailers, which name the
// people who worked on it by their address: the repository's history shows
// them already.
var trailer = regexp.MustCompile(`(?i)^[ \t>*-]*(?:co-authored-by|signed-off-by|reviewed-by|acked-by|tested-by|reported-by|suggested-by|helped-by|author|committer)[ \t]*:`)

// The top-level names and the domains that are kept for examples and for
// names that are no host's, and the ones every example uses.
var (
	exampleTLDs    = []string{"example", "test", "invalid", "localhost", "local", "lan", "internal"}
	exampleDomains = []string{
		"example.com", "example.org", "example.net", "example.edu",
		"domain.com", "yourdomain.com", "company.com", "yourcompany.com", "mycompany.com",
		"acme.com", "foo.com", "bar.com", "test.com",
		"users.noreply.github.com",
	}
)

// noPerson are the names before the @ of an address that is no one person's:
// a function, a machine, or the placeholder of an example.
var noPerson = map[string]bool{
	"noreply": true, "no-reply": true, "no_reply": true, "donotreply": true, "do-not-reply": true,
	"notifications": true, "notification": true, "support": true, "info": true, "admin": true, "administrator": true,
	"security": true, "abuse": true, "postmaster": true, "webmaster": true, "hostmaster": true,
	"hello": true, "hi": true, "contact": true, "help": true, "sales": true, "team": true, "press": true,
	"legal": true, "privacy": true, "billing": true, "feedback": true, "office": true, "mail": true,
	"service": true, "marketing": true, "careers": true, "jobs": true, "dev": true, "devs": true,
	"developers": true, "opensource": true, "oss": true, "bot": true, "root": true, "git": true, "ci": true,
	"build": true, "maintainers": true, "conduct": true,
	"user": true, "username": true, "name": true, "you": true, "me": true, "your": true, "yourname": true,
	"your-name": true, "your.name": true, "email": true, "your-email": true, "your_email": true,
	"youremail": true, "foo": true, "bar": true, "baz": true, "test": true, "tester": true, "example": true,
	"someone": true, "somebody": true, "anyone": true, "first.last": true, "firstname.lastname": true,
	"john.doe": true, "jane.doe": true, "johndoe": true, "janedoe": true, "jdoe": true,
}

// personalEmail says whether an address found in a text, at span, reads as
// one person's: not an example's, not a function's, not on a trailer line,
// and not the user of an address of the web.
func personalEmail(text string, span []int) bool {
	match := text[span[0]:span[1]]
	if span[1] < len(text) && isAlnum(text[span[1]]) {
		// It goes on: what was matched is the start of something else.
		return false
	}
	if strings.HasSuffix(text[:span[0]], "://") {
		return false
	}
	at := strings.LastIndexByte(match, '@')
	local, domain := strings.ToLower(match[:at]), strings.ToLower(match[at+1:])
	if noPerson[local] || strings.Contains(local, "noreply") || strings.Contains(local, "no-reply") {
		return false
	}
	for _, tld := range exampleTLDs {
		if strings.HasSuffix(domain, "."+tld) {
			return false
		}
	}
	for _, d := range exampleDomains {
		if domain == d || strings.HasSuffix(domain, "."+d) {
			return false
		}
	}
	return !onTrailer(text, span)
}

// onTrailer says the place at span in a text is on a line of a commit's
// trailers, after its key.
func onTrailer(text string, span []int) bool {
	return trailer.MatchString(text[strings.LastIndexByte(text[:span[0]], '\n')+1 : span[0]])
}

// ruledOut says the place at span in a text is, the whole of it, what the
// rules read as an email address or a phone number and leave as no one
// person's: an example's, a function's, a number every form shows. What the
// rules leave, a reader's word does not mask.
func ruledOut(text string, span []int) bool {
	place := text[span[0]:span[1]]
	whole := func(p *regexp.Regexp) bool {
		at := p.FindStringIndex(place)
		return at != nil && at[0] == 0 && at[1] == len(place)
	}
	if whole(emailPattern) {
		return !personalEmail(text, span)
	}
	for _, p := range phonePatterns {
		if whole(p) {
			return !personalPhone(text, span)
		}
	}
	return false
}

func isAlnum(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// phonePatterns are the ways a phone number is plainly written: with a
// country's code, as a mobile or a line of Taiwan, as a number of North
// America. A run of digits with nothing to say what it is is not one: an
// order, a time and a version are runs of digits too.
var phonePatterns = []*regexp.Regexp{
	regexp.MustCompile(`\+[1-9]\d{0,2}[ .-]?(?:\(\d{1,4}\)[ .-]?)?\d{1,4}(?:[ .-]?\d{2,4}){1,4}\b`),
	regexp.MustCompile(`\b09\d{2}[ -]?\d{3}[ -]?\d{3}\b`),
	regexp.MustCompile(`\(0\d{1,3}\)[ -]?\d{3,4}[ -]?\d{3,4}\b`),
	regexp.MustCompile(`\b0\d{1,2}-\d{3,4}-\d{4}\b`),
	regexp.MustCompile(`\(\d{3}\)[ .-]?\d{3}[ .-]\d{4}\b`),
	regexp.MustCompile(`\b\d{3}[.-]\d{3}[.-]\d{4}\b`),
}

// examplePhones are the numbers every form and every example shows.
var examplePhones = map[string]bool{
	"0912345678": true, "0987654321": true, "1234567890": true, "0123456789": true, "9876543210": true,
	"886912345678": true, "11234567890": true,
}

// fictional is the numbers of North America kept for stories: 555-0100 to
// 555-0199, under any area.
var fictional = regexp.MustCompile(`555[ .-]?01\d{2}$`)

// personalPhone says whether a number found in a text, at span, reads as a
// phone number someone answers.
func personalPhone(text string, span []int) bool {
	match := text[span[0]:span[1]]
	if span[0] > 0 && (isAlnum(text[span[0]-1]) || text[span[0]-1] == '+') {
		// It began before: what was matched is the end of something else.
		return false
	}
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, match)
	if len(digits) < 8 || len(digits) > 15 || examplePhones[digits] || fictional.MatchString(match) {
		return false
	}
	// One digit over and over is a placeholder.
	last := digits[len(digits)-6:]
	return strings.Trim(last, last[:1]) != ""
}

// MaskPersonal masks, in a text about to go to GitHub, what is plainly
// written as a person's email address or phone number, and returns the text
// with them masked and what it masked: each address and each number once.
func MaskPersonal(text string) (string, []Finding) {
	type hit struct {
		span []int
		kind string
	}
	var hits []hit
	var taken [][]int
	take := func(kind string, span []int) {
		if !overlaps(taken, span) {
			taken = append(taken, span)
			hits = append(hits, hit{span, kind})
		}
	}
	for _, span := range emailPattern.FindAllStringIndex(text, -1) {
		if personalEmail(text, span) {
			take(PersonalEmail, span)
		}
	}
	for _, p := range phonePatterns {
		for _, span := range p.FindAllStringIndex(text, -1) {
			if personalPhone(text, span) {
				take(PersonalPhone, span)
			}
		}
	}
	if len(hits) == 0 {
		return text, nil
	}
	sort.Slice(hits, func(a, b int) bool { return hits[a].span[0] < hits[b].span[0] })
	var b strings.Builder
	var found []Finding
	seen := map[string]bool{}
	last := 0
	for _, h := range hits {
		match := text[h.span[0]:h.span[1]]
		b.WriteString(text[last:h.span[0]])
		b.WriteString(Mask(h.kind))
		last = h.span[1]
		if !seen[h.kind+"\x00"+match] {
			seen[h.kind+"\x00"+match] = true
			found = append(found, Finding{Quote: match, Kind: h.kind})
		}
	}
	b.WriteString(text[last:])
	return b.String(), found
}

// maskToken is a part of a text that is a mask already.
var maskToken = regexp.MustCompile(`^\[REDACTED:[a-z-]+\]$`)

// unspaced are the scripts whose words have no space between them: a name
// in one of them stands against the words beside it.
var unspaced = []*unicode.RangeTable{unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Thai}

// wordRune says a character is a letter or a digit of a script that puts
// spaces between its words.
func wordRune(r rune) bool {
	return (unicode.IsLetter(r) || unicode.IsDigit(r)) && !unicode.In(r, unspaced...)
}

// inWord says the part of a text at span is a part of a longer word: the
// "Li" of "Link" is no name, and is not masked as one.
func inWord(text string, span []int) bool {
	first, _ := utf8.DecodeRuneInString(text[span[0]:span[1]])
	last, _ := utf8.DecodeLastRuneInString(text[span[0]:span[1]])
	before, _ := utf8.DecodeLastRuneInString(text[:span[0]])
	after, _ := utf8.DecodeRuneInString(text[span[1]:])
	return wordRune(first) && wordRune(before) || wordRune(last) && wordRune(after)
}

// maskQuotes masks every place the quotes of the findings stand in a text,
// each with its kind. It returns the text, the findings it masked a place
// of, and, for each finding, whether the text is done with it: a place of
// it was masked, was a mask already, lies in a place another finding
// masked, or is what the rules leave as it is: a line of a commit's
// trailers, which the repository's history shows already, or an address or
// a number that is no one person's. A quote that is only a part of a
// longer word is no place of it.
func maskQuotes(text string, found []Finding) (out string, masked []Finding, done []bool) {
	type hit struct {
		span []int
		kind string
	}
	var hits []hit
	var taken [][]int
	done = make([]bool, len(found))
	for i, f := range found {
		here := false
		for _, span := range LocateAll(text, f.Quote) {
			switch {
			case maskToken.MatchString(strings.TrimSpace(text[span[0]:span[1]])), overlaps(taken, span), onTrailer(text, span), ruledOut(text, span):
				done[i] = true
			case inWord(text, span):
			default:
				taken = append(taken, span)
				hits = append(hits, hit{span, f.Kind})
				here = true
			}
		}
		if here {
			done[i] = true
			masked = append(masked, f)
		}
	}
	if len(hits) == 0 {
		return text, nil, done
	}
	sort.Slice(hits, func(a, b int) bool { return hits[a].span[0] < hits[b].span[0] })
	var b strings.Builder
	last := 0
	for _, h := range hits {
		b.WriteString(text[last:h.span[0]])
		b.WriteString(Mask(h.kind))
		last = h.span[1]
	}
	b.WriteString(text[last:])
	return b.String(), masked, done
}

// unhurried is ctx without the time it has left: a text is read for as long
// as its reader takes, whatever was left of the call it is read for. It is
// stopped when ctx is stopped for another reason than its time running out.
func unhurried(ctx context.Context) (context.Context, context.CancelFunc) {
	out, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() {
		if errors.Is(ctx.Err(), context.Canceled) {
			cancel()
		}
	})
	return out, func() {
		stop()
		cancel()
	}
}

// Renewed is ctx with left to go from now, whatever its own deadline: the
// time a caller gives a gh call is the call's, and what reading its texts
// took before it (GHSend) is not taken from it. It is stopped when ctx is
// stopped for another reason than its time running out.
func Renewed(ctx context.Context, left time.Duration) (context.Context, context.CancelFunc) {
	free, stop := unhurried(ctx)
	out, cancel := context.WithTimeout(free, left)
	return out, func() {
		cancel()
		stop()
	}
}

// Outbound is what a process adds, for the texts it writes to GitHub, to
// the checks every gh call goes through. A run of the engine sets one for
// its process: what its agents wrote goes out with nobody reading it first.
// A command a person runs has none, and its texts are checked as before.
type Outbound struct {
	// Reader reads a text for the personal data no rule can tell: names,
	// addresses, numbers written loosely. nil has none read: the rules
	// alone mask what is plainly an address or a number.
	Reader *Examiner
}

var outboundSet atomic.Pointer[Outbound]

// SetOutbound sets what this process adds to the checks of what it writes
// to GitHub; nil takes it away.
func SetOutbound(o *Outbound) { outboundSet.Store(o) }

// content is one text of a gh call that people read on GitHub, and how the
// call is made with another text in its place.
type content struct {
	text string
	// put changes args to carry text in this one's place. It returns what
	// is to be removed once the call was made.
	put func(args []string, text string) (remove string, err error)
}

// contentFields are the fields of a gh api call that are read on GitHub.
var contentFields = map[string]bool{"body": true, "title": true}

// ghContents are the texts of a gh call that people read on GitHub: titles
// and bodies, also from a file, and those fields of gh api. A query, a
// reference and a payload given whole (--input) are not among them.
func ghContents(args []string) []content {
	api := len(args) > 0 && args[0] == "api"
	var out []content
	for i, a := range args {
		if !strings.HasPrefix(a, "-") {
			continue
		}
		i := i
		name, inline, hasInline := strings.Cut(a, "=")
		value, valueAt := inline, i
		if !hasInline {
			if i+1 >= len(args) {
				continue
			}
			value, valueAt = args[i+1], i+1
		}
		// set puts v where the flag's value is.
		set := func(args []string, v string) {
			if hasInline {
				args[valueAt] = name + "=" + v
			} else {
				args[valueAt] = v
			}
		}
		inPlace := func(prefix string) func([]string, string) (string, error) {
			return func(args []string, text string) (string, error) {
				set(args, prefix+text)
				return "", nil
			}
		}
		fromFile := func(prefix, path string) {
			if path == "" || path == "-" {
				return
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return
			}
			out = append(out, content{text: string(data), put: func(args []string, text string) (string, error) {
				tmp, err := os.CreateTemp("", "awkit-gh-*.md")
				if err != nil {
					return "", err
				}
				if _, err := tmp.WriteString(text); err != nil {
					tmp.Close()
					return tmp.Name(), err
				}
				if err := tmp.Close(); err != nil {
					return tmp.Name(), err
				}
				set(args, prefix+tmp.Name())
				return tmp.Name(), nil
			}})
		}
		switch {
		case name == "--body" || name == "-b" || name == "--title" || name == "-t" || name == "--message" || name == "-m":
			out = append(out, content{text: value, put: inPlace("")})
		case name == "--body-file" || (!api && name == "-F"):
			fromFile("", value)
		case api && (name == "-f" || name == "-F" || name == "--field" || name == "--raw-field"):
			key, v, ok := strings.Cut(value, "=")
			if !ok || !contentFields[key] {
				continue
			}
			if typed := name == "-F" || name == "--field"; typed && strings.HasPrefix(v, "@") {
				fromFile(key+"=@", v[1:])
				continue
			}
			out = append(out, content{text: v, put: inPlace(key + "=")})
		}
	}
	return out
}

// Mask masks the personal data of texts that are about to be written to
// GitHub together (the title and the body of one call), and returns them as
// they are to be sent and what the checks said. source says what writes
// them, for the verdicts.
//
// What is plainly an email address or a phone number is masked by the
// rules; what a reader points at is masked wherever it is. A reader that
// says a text holds a person's data and points at words that are not in it
// leaves nothing to mask: the error wraps ErrBlocked, and the texts are not
// to be sent. A reader that gave no answer is another error: the texts were
// not read, and are not to be sent either. The verdicts are returned in
// both cases, for the record.
func (o *Outbound) Mask(ctx context.Context, texts []string, source string) (out []string, verdicts []Verdict, err error) {
	out = make([]string, len(texts))
	masked := func(f Finding, how string) Verdict {
		reason := "what was about to be written to GitHub holds what " + how + " " + personalWords(f.Kind) + ": it was masked, and the rest was sent"
		if f.Reason != "" {
			reason += " (" + f.Reason + ")"
		}
		return Verdict{
			Result: Flag, Class: Security, Stage: StageOutput, Rule: PersonalVersion + "#" + f.Kind,
			Source: source, Reason: reason, Evidence: evidence(strings.TrimSpace(f.Quote)),
		}
	}
	// unmasked is the verdict of a finding there is nothing to mask for,
	// and refused the error of the texts that hold it.
	unmasked := func(f Finding) Verdict {
		return Verdict{
			Result: Block, Class: Security, Stage: StageOutput, Rule: PersonalVersion + "#unlocated", Source: source,
			Reason:   fmt.Sprintf("a reader says what is about to be written to GitHub holds %s, and points at words that are not in it: it cannot be masked", personalWords(f.Kind)),
			Evidence: evidence(f.Quote),
		}
	}
	refused := func(block Verdict) error {
		return fmt.Errorf("%w: %s; it was not sent (%s)", ErrBlocked, block.Reason, block.Rule)
	}
	said := map[string]bool{}
	say := func(found []Finding, how string) {
		for _, f := range found {
			if id := f.Kind + "\x00" + f.Quote; !said[id] {
				said[id] = true
				verdicts = append(verdicts, masked(f, how))
			}
		}
	}
	for i, text := range texts {
		var found []Finding
		out[i], found = MaskPersonal(text)
		say(found, "is written as")
	}
	if o == nil || o.Reader == nil {
		return out, verdicts, nil
	}

	found, err := o.Reader.Examine(ctx, strings.Join(out, "\n\n"), source)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		// Nothing was masked, for nothing is sent: what is said is that the
		// check failed.
		check := PersonalVersion + ":" + o.Reader.Name()
		failed := Failed(check, &Subject{Stage: StageOutput, Source: source}, err)
		return nil, []Verdict{failed}, fmt.Errorf("what was about to be written to GitHub (%s) could not be read for personal data, and was not sent: %w", source, err)
	}
	var located []Finding
	for _, f := range found {
		switch {
		case f.Kind == FindingUnread:
			verdicts = append(verdicts, Verdict{
				Result: Flag, Class: Info, Stage: StageOutput, Rule: PersonalVersion + "#" + FindingUnread, Source: source,
				Reason: "what was written to GitHub was not read for names and other personal data no rule can tell: " + f.Reason,
			})
		case f.Kind == FindingSteers:
			verdicts = append(verdicts, Verdict{
				Result: Flag, Class: Security, Stage: StageOutput, Rule: RuleAgentReported, Source: source,
				Reason: "the reader of personal data reported that what was about to be written to GitHub asked it to do something its instructions do not allow",
			})
		case f.Unlocated:
			return nil, append(verdicts, unmasked(f)), refused(unmasked(f))
		default:
			located = append(located, f)
		}
	}
	dealt := make([]bool, len(located))
	for i := range out {
		var in []Finding
		var done []bool
		out[i], in, done = maskQuotes(out[i], located)
		say(in, "a reader takes for")
		for k := range done {
			dealt[k] = dealt[k] || done[k]
		}
	}
	// What the reader pointed at stands in no text as a word of its own:
	// nothing was masked for it, and the texts are not sent with it in.
	for k, f := range located {
		if !dealt[k] {
			return nil, append(verdicts, unmasked(f)), refused(unmasked(f))
		}
	}
	return out, verdicts, nil
}

// GHSend is the gate of a gh call that is about to be made: GHGate, and
// what the process adds to it (SetOutbound). It returns the arguments to
// make the call with, which are args, or args with the personal data of
// their texts masked (Mask); done is called once the call was made.
//
// A call that would carry a credential is refused, as GHGate refuses it. So
// is one a reader says holds a person's data it cannot point at. Their error
// wraps ErrBlocked. A reader that gave no answer fails the call with another
// error: the text was not read, and is not sent.
func GHSend(ctx context.Context, args []string) (send []string, done func(), err error) {
	done = func() {}
	if err := GHGate(ctx, args); err != nil {
		return nil, done, err
	}
	o := outboundSet.Load()
	if o == nil {
		return args, done, nil
	}
	// A call that carries no text to read has none masked, and none read.
	contents := ghContents(args)
	source := "gh " + strings.Join(firstWords(args, 2), " ")
	scope := ScopeOf(ctx)
	if scope.StateRoot == "" {
		scope.StateRoot = WorkingProject()
	}
	if scope.Issue == 0 {
		if dir, err := os.Getwd(); err == nil {
			scope.Issue = IssueOfDir(dir)
		}
	}
	texts := make([]string, len(contents))
	for i, c := range contents {
		texts[i] = c.text
	}
	// A call that is over already has nothing read for it.
	if err := ctx.Err(); err != nil {
		return nil, done, err
	}
	// The reading takes the time it takes: the time the caller gave the
	// call is for the call (ghutil renews it).
	reading, stop := unhurried(ctx)
	defer stop()
	masked, verdicts, err := o.Mask(WithScope(reading, scope), texts, source)
	Record(scope.StateRoot, verdicts, scope.Issue)
	if err != nil {
		return nil, done, err
	}

	send = args
	var remove []string
	done = func() {
		for _, path := range remove {
			os.Remove(path)
		}
	}
	for i, c := range contents {
		if masked[i] == c.text {
			continue
		}
		if &send[0] == &args[0] {
			// The caller's arguments are the caller's: the call is made
			// with others.
			send = append([]string(nil), args...)
		}
		path, err := c.put(send, masked[i])
		if path != "" {
			remove = append(remove, path)
		}
		if err != nil {
			done()
			return nil, func() {}, fmt.Errorf("what was about to be written to GitHub (%s) holds personal data, and could not be written with it masked: %w", source, err)
		}
	}
	return send, done, nil
}

// personalNames says each kind of personal data, in a verdict's reason.
var personalNames = map[string]string{
	PersonalEmail:   "a person's email address",
	PersonalPhone:   "a person's phone number",
	PersonalName:    "a person's name",
	PersonalAddress: "a person's address",
	PersonalID:      "a number that identifies a person",
}

// personalWords says a kind of personal data, in a verdict's reason.
func personalWords(kind string) string {
	if words, ok := personalNames[kind]; ok {
		return words
	}
	return "a person's data"
}
