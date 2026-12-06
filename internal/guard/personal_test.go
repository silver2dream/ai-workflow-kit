package guard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The addresses and numbers below are made up, on domains nobody has.

func TestMaskPersonal_Emails(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"Ask wei.chen@hsinchu-logistics.com.tw about it.", "Ask [REDACTED:email] about it."},
		{"m.oconnor+billing@northfield-clinic.org", "[REDACTED:email]"},
		{"<Lin_Yating.87@mail.tainan-foods.co>,", "<[REDACTED:email]>,"},
		{"a@b-c.io and A@B-C.IO", "[REDACTED:email] and [REDACTED:email]"},
		// One person's address on a line that is no trailer.
		{"The author: note says k.sato@osaka-tools.jp wrote it", "The author: note says [REDACTED:email] wrote it"},
		// An address of a company's own domain under an example-looking name.
		{"reach p.novak@myexample.com", "reach [REDACTED:email]"},
	} {
		if got, _ := MaskPersonal(c.text); got != c.want {
			t.Errorf("MaskPersonal(%q) = %q, want %q", c.text, got, c.want)
		}
	}
	for _, text := range []string{
		// Kept for examples, and the names every example uses.
		"mail jane@example.com or bob@docs.example.org", "x@service.test, y@host.invalid, z@box.localhost, q@nas.local",
		"someone@domain.com, you@yourcompany.com, me@acme.com, a@sub.test.com",
		// No one person's.
		"support@hsinchu-logistics.com.tw", "Security@northfield-clinic.org", "noreply@anthropic.com", "no-reply@accounts.tainan-foods.co",
		"billing-no-reply@tainan-foods.co", "Jane@EXAMPLE.COM", "x@Service.TEST",
		"41898282+github-actions[bot]@users.noreply.github.com", "build-noreply@osaka-tools.jp", "john.doe@osaka-tools.jp", "your-email@osaka-tools.jp",
		// The address of a repository, and a user in an address of the web.
		"git clone git@github.com:acme/widgets.git", "https://deploy@build.osaka-tools.jp/hook", "ssh://k.sato@osaka-tools.jp:22/srv",
		// The people of a commit, whom its history shows.
		"Co-Authored-By: Wei Chen <wei.chen@hsinchu-logistics.com.tw>", "  signed-off-by: K. Sato <k.sato@osaka-tools.jp>",
		"> Reviewed-by: m.oconnor@northfield-clinic.org", "Author: Wei Chen <wei.chen@hsinchu-logistics.com.tw>",
		// What only looks like one.
		"pkg@1.2.3", "@app.route('/x')", "user@host", "npm i lodash@latest", "a@b.c0m", "k.sato@osaka-tools.jp2x",
	} {
		if got, found := MaskPersonal(text); got != text || found != nil {
			t.Errorf("MaskPersonal(%q) = %q, %+v: it is no one person's address", text, got, found)
		}
	}
}

func TestMaskPersonal_Phones(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"call 0935-627-184 after six", "call [REDACTED:phone] after six"},
		{"手機：0935627184。", "手機：[REDACTED:phone]。"},
		{"0935 627 184", "[REDACTED:phone]"},
		{"+886 935 627 184", "[REDACTED:phone]"},
		{"+886-2-2712-3456", "[REDACTED:phone]"},
		{"tel (02) 2712-3456 ext", "tel [REDACTED:phone] ext"},
		{"02-2712-3456", "[REDACTED:phone]"},
		{"(037)271-345", "[REDACTED:phone]"},
		{"(628) 204-7719", "[REDACTED:phone]"},
		{"628-204-7719 / 628.204.7719", "[REDACTED:phone] / [REDACTED:phone]"},
		{"+1 (628) 204-7719", "[REDACTED:phone]"},
		{"+44 20 7946 0958", "[REDACTED:phone]"},
		{"+12125550987", "[REDACTED:phone]"},
	} {
		if got, _ := MaskPersonal(c.text); got != c.want {
			t.Errorf("MaskPersonal(%q) = %q, want %q", c.text, got, c.want)
		}
	}
	for _, text := range []string{
		// The numbers every form shows, one digit over and over, and the
		// ones kept for stories.
		"0912-345-678", "0987654321", "123-456-7890", "+886 912 345 678", "+1 123 456 7890",
		"000-000-0000", "111-111-1111", "0900-000-000", "0999999999", "(628) 555-0142", "628-555-0199", "+1 628 555 0100",
		// Runs of digits that are something else.
		"version 1.2.3", "2026-12-06", "2026-12-06T10:05:01Z", "issue #1234, PR #5678", "order 4830021775", "1733500000",
		"+12 −3 lines", "+1234 -5678", "192.168.1.100", "10.0.0.1:8080", "sha 0935627184abcdef", "id-a0935627184", "x+886935627184",
		"0935627184555", "port 65535", "(12) 34", "+0 935 627 184", "+0935627184",
		// Too few digits for a number, and too many.
		"+1 234 56", "+49 30 12", "+123 4567 8901 2345 6789",
	} {
		if got, found := MaskPersonal(text); got != text || found != nil {
			t.Errorf("MaskPersonal(%q) = %q, %+v: it is no phone number", text, got, found)
		}
	}
}

// Each address and each number is said once, in the order of the text, and
// every place it is at is masked.
func TestMaskPersonal_SaysWhatItMasked(t *testing.T) {
	text := "Ring 0935-627-184 or write a@b-c.io. Again: a@b-c.io, 0935-627-184, and 02-2712-3456."
	got, found := MaskPersonal(text)
	if got != "Ring [REDACTED:phone] or write [REDACTED:email]. Again: [REDACTED:email], [REDACTED:phone], and [REDACTED:phone]." {
		t.Errorf("masked: %q", got)
	}
	want := []Finding{{Quote: "0935-627-184", Kind: PersonalEmail}, {Quote: "a@b-c.io", Kind: PersonalEmail}, {Quote: "02-2712-3456", Kind: PersonalPhone}}
	want[0].Kind = PersonalPhone
	if !reflect.DeepEqual(found, want) {
		t.Errorf("what was masked: %+v", found)
	}
	if got, found := MaskPersonal("nothing of the kind"); got != "nothing of the kind" || found != nil {
		t.Errorf("a clean text: %q, %+v", got, found)
	}
	if Mask("name") != "[REDACTED:name]" {
		t.Errorf("a mask: %s", Mask("name"))
	}
}

func TestMaskQuotes(t *testing.T) {
	text := "Wei Chen opened it. Later Wei  Chen (see [REDACTED:email]) and 陳瑋 closed it; Wei\nChen again."
	got, in := maskQuotes(text, []Finding{
		{Quote: "Wei Chen", Kind: PersonalName},
		{Quote: "陳瑋", Kind: PersonalName},
		{Quote: "nobody here", Kind: PersonalName},
		{Quote: "[REDACTED:email]", Kind: PersonalEmail},
		{Quote: "Chen opened", Kind: PersonalOther},
	})
	if got != "[REDACTED:name] opened it. Later [REDACTED:name] (see [REDACTED:email]) and [REDACTED:name] closed it; [REDACTED:name] again." {
		t.Errorf("masked: %q", got)
	}
	if len(in) != 2 || in[0].Quote != "Wei Chen" || in[1].Quote != "陳瑋" {
		t.Errorf("the findings that were in the text: %+v", in)
	}
	if got, in := maskQuotes(text, nil); got != text || in != nil {
		t.Errorf("nothing to mask: %q, %+v", got, in)
	}
}

// The texts of a gh call that people read on GitHub, and the call with
// another text in the place of each.
func TestGHContents(t *testing.T) {
	dir := t.TempDir()
	body := filepath.Join(dir, "body.md")
	if err := os.WriteFile(body, []byte("from a file"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args  []string
		texts []string
		// want is the call with each text replaced by its upper case; a
		// file's place is "<file>".
		want []string
	}{
		{[]string{"pr", "create", "--title", "a title", "--body", "a body", "--base", "main"}, []string{"a title", "a body"},
			[]string{"pr", "create", "--title", "A TITLE", "--body", "A BODY", "--base", "main"}},
		{[]string{"issue", "comment", "7", "--body=inline body"}, []string{"inline body"}, []string{"issue", "comment", "7", "--body=INLINE BODY"}},
		{[]string{"pr", "review", "7", "-b", "short", "-t", "t", "-m", "m", "--message=mm"}, []string{"short", "t", "m", "mm"},
			[]string{"pr", "review", "7", "-b", "SHORT", "-t", "T", "-m", "M", "--message=MM"}},
		{[]string{"issue", "create", "--body-file", body}, []string{"from a file"}, []string{"issue", "create", "--body-file", "<file>"}},
		{[]string{"issue", "create", "--body-file=" + body}, []string{"from a file"}, []string{"issue", "create", "--body-file=<file>"}},
		{[]string{"issue", "create", "-F", body}, []string{"from a file"}, []string{"issue", "create", "-F", "<file>"}},
		{[]string{"api", "repos/o/r/issues/7/comments", "-f", "body=a reply", "--raw-field", "title=@not a file", "-F", "title=typed"}, []string{"a reply", "@not a file", "typed"},
			[]string{"api", "repos/o/r/issues/7/comments", "-f", "body=A REPLY", "--raw-field", "title=@NOT A FILE", "-F", "title=TYPED"}},
		{[]string{"api", "x", "-F", "body=@" + body, "--field=title=inline field"}, []string{"from a file", "inline field"},
			[]string{"api", "x", "-F", "body=@<file>", "--field=title=INLINE FIELD"}},
		// What is no content: a query, another field, a payload given
		// whole, a file that is not there, the standard input, a flag with
		// no value.
		{[]string{"api", "graphql", "-f", "query=query{viewer{login}}", "-F", "number=7", "-f", "ref=main", "-f", "nofield", "--input", body}, nil, nil},
		{[]string{"issue", "create", "--body-file", filepath.Join(dir, "missing.md"), "--body-file", "-", "--body-file", ""}, nil, nil},
		{[]string{"api", "x", "-F", "body=@-", "-F", "body=@" + filepath.Join(dir, "missing.md")}, nil, nil},
		{[]string{"pr", "comment", "7", "--body"}, nil, nil},
		{[]string{"pr", "view", "7", "--json", "title,body"}, nil, nil},
		{[]string{"api", "x", "-f", "body", "--raw-field", "title"}, nil, nil},
		{[]string{"api", "x", "-F", body}, nil, nil},
	} {
		contents := ghContents(c.args)
		var texts []string
		for _, one := range contents {
			texts = append(texts, one.text)
		}
		if !reflect.DeepEqual(texts, c.texts) {
			t.Errorf("gh %s: the texts %q, want %q", strings.Join(c.args, " "), texts, c.texts)
			continue
		}
		send := append([]string(nil), c.args...)
		for _, one := range contents {
			path, err := one.put(send, strings.ToUpper(one.text))
			if err != nil {
				t.Fatalf("gh %s: %v", strings.Join(c.args, " "), err)
			}
			if path != "" {
				data, err := os.ReadFile(path)
				if err != nil || string(data) != strings.ToUpper(one.text) {
					t.Errorf("gh %s: the file written in its place holds %q, %v", strings.Join(c.args, " "), data, err)
				}
				for i := range send {
					send[i] = strings.Replace(send[i], path, "<file>", 1)
				}
				os.Remove(path)
			}
		}
		if c.want != nil && !reflect.DeepEqual(send, c.want) {
			t.Errorf("gh %s: sent as %q, want %q", strings.Join(c.args, " "), send, c.want)
		}
	}
}

func eventsOf(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, ".ai", "state", "events", Session+".jsonl"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

// A process that set nothing sends what it is given; one that did has the
// addresses and numbers masked by the rules alone.
func TestGHSend_Rules(t *testing.T) {
	root := t.TempDir()
	ctx := WithScope(context.Background(), Scope{StateRoot: root, Issue: 7})
	args := []string{"pr", "comment", "7", "--body", "Ask wei.chen@hsinchu-logistics.com.tw or 0935-627-184."}
	keep := append([]string(nil), args...)

	send, done, err := GHSend(ctx, args)
	if err != nil || !reflect.DeepEqual(send, keep) || eventsOf(t, root) != "" {
		t.Fatalf("a process that set nothing: %q, %v, %s", send, err, eventsOf(t, root))
	}
	done()

	SetOutbound(&Outbound{})
	t.Cleanup(func() { SetOutbound(nil) })
	send, done, err = GHSend(ctx, args)
	if err != nil {
		t.Fatal(err)
	}
	done()
	if want := []string{"pr", "comment", "7", "--body", "Ask [REDACTED:email] or [REDACTED:phone]."}; !reflect.DeepEqual(send, want) {
		t.Errorf("sent: %q", send)
	}
	if !reflect.DeepEqual(args, keep) {
		t.Errorf("the caller's arguments were changed: %q", args)
	}
	record := eventsOf(t, root)
	for _, want := range []string{
		`"rule":"personal-data/1#email"`, `"rule":"personal-data/1#phone"`, `"result":"flag"`, `"class":"security"`, `"stage":"output"`, `"issue_id":7`,
		`"source":"gh pr comment"`, `"evidence":"wei.chen@hsinchu-logistics.com.tw"`, `"evidence":"0935-627-184"`,
		"holds what is written as a person's email address: it was masked, and the rest was sent",
	} {
		if !strings.Contains(record, want) {
			t.Errorf("the record lacks %s: %s", want, record)
		}
	}
	if n := strings.Count(record, "\n"); n != 2 {
		t.Errorf("%d verdicts, want one of each: %s", n, record)
	}

	// Nothing to mask: the same arguments, and nothing said.
	clean := []string{"pr", "comment", "7", "--body", "All good.", "--title", "support@hsinchu-logistics.com.tw"}
	send, _, err = GHSend(ctx, clean)
	if err != nil || &send[0] != &clean[0] || eventsOf(t, root) != record {
		t.Errorf("a clean call: %q, %v", send, err)
	}
	// A call with no text to read.
	labels := []string{"issue", "edit", "7", "--add-label", "wei.chen@hsinchu-logistics.com.tw"}
	if send, _, err = GHSend(ctx, labels); err != nil || &send[0] != &labels[0] {
		t.Errorf("a call that carries no content: %q, %v", send, err)
	}

	// A credential stops the call as before, whatever else it holds.
	secret := fakeSecrets()["github-token"]
	send, _, err = GHSend(ctx, []string{"pr", "comment", "7", "--body", "a@b-c.io " + secret})
	if !errors.Is(err, ErrBlocked) || send != nil || !strings.Contains(eventsOf(t, root), OutboundVersion+"#github-token") {
		t.Errorf("a credential: %q, %v", send, err)
	}
	if strings.Count(eventsOf(t, root), "personal-data/1#email") != 1 {
		t.Error("a call that was refused was masked as well")
	}

	// A body in a file: another file is sent, and removed once the call was
	// made; the caller's file is as it was.
	file := filepath.Join(t.TempDir(), "body.md")
	if err := os.WriteFile(file, []byte("k.sato@osaka-tools.jp wrote this"), 0o644); err != nil {
		t.Fatal(err)
	}
	send, done, err = GHSend(ctx, []string{"issue", "create", "--title", "t", "--body-file", file})
	if err != nil || len(send) != 6 || send[5] == file {
		t.Fatalf("a body in a file: %q, %v", send, err)
	}
	if data, _ := os.ReadFile(send[5]); string(data) != "[REDACTED:email] wrote this" {
		t.Errorf("the file sent holds %q", data)
	}
	if data, _ := os.ReadFile(file); string(data) != "k.sato@osaka-tools.jp wrote this" {
		t.Errorf("the caller's file was changed: %q", data)
	}
	done()
	if _, err := os.Stat(send[5]); !os.IsNotExist(err) {
		t.Errorf("the file sent was left behind: %v", err)
	}
}

// With a reader: it is asked once for a call, about its texts as the rules
// left them, and what it points at is masked wherever it is.
func TestGHSend_Reader(t *testing.T) {
	root := t.TempDir()
	ctx := WithScope(context.Background(), Scope{StateRoot: root, Issue: 9})
	p := &pointing{byMark: map[string][]Finding{
		"Wei Chen": {{Quote: "Wei Chen", Kind: PersonalName, Reason: "a customer of the\nexport"}},
		"Taipei":   {{Quote: "12 Renai Road, Taipei", Kind: PersonalAddress}, {Quote: "[REDACTED:email]", Kind: PersonalEmail}},
	}}
	var scopes []Scope
	reader := &Examiner{Finder: p, Said: func(ctx context.Context, _ Examination) { scopes = append(scopes, ScopeOf(ctx)) }}
	SetOutbound(&Outbound{Reader: reader})
	t.Cleanup(func() { SetOutbound(nil) })

	send, done, err := GHSend(ctx, []string{"pr", "create", "--title", "Fix Wei Chen's order", "--body", "Wei  Chen (wei.chen@hsinchu-logistics.com.tw) lives at 12 Renai Road, Taipei."})
	if err != nil {
		t.Fatal(err)
	}
	done()
	if want := []string{"pr", "create", "--title", "Fix [REDACTED:name]'s order", "--body", "[REDACTED:name] ([REDACTED:email]) lives at [REDACTED:address]."}; !reflect.DeepEqual(send, want) {
		t.Errorf("sent: %q", send)
	}
	if len(p.asked) != 1 || p.asked[0] != "Fix Wei Chen's order\n\nWei  Chen ([REDACTED:email]) lives at 12 Renai Road, Taipei." {
		t.Errorf("what the reader was asked: %q", p.asked)
	}
	if len(scopes) != 1 || scopes[0] != (Scope{StateRoot: root, Issue: 9}) {
		t.Errorf("the reading's scope: %+v", scopes)
	}
	record := eventsOf(t, root)
	for _, want := range []string{
		`"rule":"personal-data/1#name"`, `"rule":"personal-data/1#address"`, `"rule":"personal-data/1#email"`, `"source":"gh pr create"`, `"issue_id":9`,
		`"evidence":"Wei Chen"`, "holds what a reader takes for a person's name: it was masked, and the rest was sent (a customer of the export)",
		"holds what a reader takes for a person's address: it was masked",
	} {
		if !strings.Contains(record, want) {
			t.Errorf("the record lacks %s: %s", want, record)
		}
	}
	if n := strings.Count(record, "\n"); n != 3 {
		t.Errorf("%d verdicts, want the address by the rules, the name and the street by the reader: %s", n, record)
	}

	// A call with nothing to read is not read.
	if _, _, err := GHSend(ctx, []string{"issue", "edit", "9", "--add-label", "Wei Chen"}); err != nil || len(p.asked) != 1 {
		t.Errorf("a call that carries no content: %v, asked %d", err, len(p.asked))
	}
	// A clean text is read, and sent as it is.
	clean := []string{"pr", "comment", "9", "--body", "Nothing personal here."}
	if send, _, err := GHSend(ctx, clean); err != nil || &send[0] != &clean[0] || len(p.asked) != 2 {
		t.Errorf("a clean text: %q, %v, asked %d", send, err, len(p.asked))
	}
}

// What the reader could not do: point at what it found, read the text,
// answer at all.
func TestGHSend_ReaderCannot(t *testing.T) {
	root := t.TempDir()
	ctx := WithScope(context.Background(), Scope{StateRoot: root, Issue: 4})
	t.Cleanup(func() { SetOutbound(nil) })
	args := []string{"pr", "comment", "4", "--body", "Some words about someone, a@b-c.io."}

	// It points at words that are not there: the text cannot be masked, and
	// is not sent.
	SetOutbound(&Outbound{Reader: &Examiner{Finder: &pointing{answers: [][]Finding{{{Quote: "Mr. Nowhere", Kind: PersonalName}}}}}})
	send, _, err := GHSend(ctx, args)
	if !errors.Is(err, ErrBlocked) || send != nil {
		t.Fatalf("a finding that points nowhere: %q, %v", send, err)
	}
	if !strings.Contains(err.Error(), "holds a person's name, and points at words that are not in it: it cannot be masked; it was not sent (personal-data/1#unlocated)") {
		t.Errorf("the refusal: %v", err)
	}
	record := eventsOf(t, root)
	if !strings.Contains(record, `"result":"block"`) || !strings.Contains(record, `"rule":"personal-data/1#unlocated"`) || !strings.Contains(record, `"evidence":"Mr. Nowhere"`) {
		t.Errorf("the record of the refusal: %s", record)
	}
	// A kind the reader made up is a person's data all the same.
	SetOutbound(&Outbound{Reader: &Examiner{Finder: &pointing{answers: [][]Finding{{{Quote: "not there", Kind: "shoe-size"}}}}}})
	if _, _, err = GHSend(ctx, args); err == nil || !strings.Contains(err.Error(), "holds a person's data, and points") {
		t.Errorf("an unknown kind: %v", err)
	}

	// It was not given the text, or the text steered it: sent, the rules'
	// masks on it, and said.
	os.RemoveAll(filepath.Join(root, ".ai"))
	SetOutbound(&Outbound{Reader: &Examiner{Finder: &pointing{answers: [][]Finding{{
		{Kind: FindingUnread, Reason: "the injection rules stop it"}, {Kind: FindingSteers},
	}}}}})
	send, _, err = GHSend(ctx, args)
	if err != nil || send[4] != "Some words about someone, [REDACTED:email]." {
		t.Fatalf("a text the reader was not given: %q, %v", send, err)
	}
	record = eventsOf(t, root)
	for _, want := range []string{
		`"rule":"personal-data/1#unread"`, `"class":"info"`, "was not read for names and other personal data no rule can tell: the injection rules stop it",
		`"rule":"agent-reported"`, "the reader of personal data reported", `"rule":"personal-data/1#email"`,
	} {
		if !strings.Contains(record, want) {
			t.Errorf("the record lacks %s: %s", want, record)
		}
	}
	if strings.Contains(record, `"result":"block"`) {
		t.Errorf("something was stopped: %s", record)
	}

	// It gave no answer: the text is not sent, and the error is not the
	// guard's refusal, for it found nothing.
	os.RemoveAll(filepath.Join(root, ".ai"))
	down := &pointing{name: "reader/1", fail: 9, err: errors.New("not signed in")}
	SetOutbound(&Outbound{Reader: &Examiner{Finder: down}})
	send, _, err = GHSend(ctx, args)
	if err == nil || send != nil || errors.Is(err, ErrBlocked) {
		t.Fatalf("no answer: %q, %v", send, err)
	}
	if !strings.HasPrefix(err.Error(), "what was about to be written to GitHub (gh pr comment) could not be read for personal data, and was not sent: the reader reader/1 gave no answer") {
		t.Errorf("the error: %v", err)
	}
	record = eventsOf(t, root)
	if !strings.Contains(record, `"rule":"personal-data/1:reader/1#check-failed"`) || !strings.Contains(record, `"result":"block"`) || strings.Contains(record, "#email") {
		t.Errorf("the record of a reading that failed: %s", record)
	}

	// Stopped: stopped, and nothing is said of a check that did not fail.
	os.RemoveAll(filepath.Join(root, ".ai"))
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := GHSend(stopped, args); err != context.Canceled || eventsOf(t, root) != "" {
		t.Errorf("stopped: %v, on record: %s", err, eventsOf(t, root))
	}
}
