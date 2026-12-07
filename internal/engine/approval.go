package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/lanenote"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/ticket"
	"github.com/silver2dream/ai-workflow-kit/internal/worker"
)

// The owner's gate (design.md §10, task 2.5). A change the review approved
// that is plainly high risk waits for its owner (awaiting_approval) before
// it goes to the merge queue: its ticket says so, or the change touches what
// the high-risk rules name (guard.HighRisk). The owner approves it, and it
// is queued, or returns it, and their reason goes to the next dispatch as
// their word.

// ApprovalRequest is what the owner is shown of a change that waits for
// them: why it is high risk, and what its review said.
type ApprovalRequest struct {
	Issue int `json:"issue"`
	PR    int `json:"pr"`
	// Head is the commit the review approved.
	Head    string             `json:"head,omitempty"`
	Reasons []guard.RiskReason `json:"reasons"`
	// Moderation is what the moderator pointed at in what the change adds
	// to the product's content (guardrails.moderation), with the words
	// themselves: they are kept on this computer, and not written to GitHub.
	Moderation []guard.Moderated `json:"moderation,omitempty"`
	// Score and Summary are the review's.
	Score   int    `json:"score,omitempty"`
	Summary string `json:"summary,omitempty"`
	// Files are the files of the change, as the diff the review read has
	// them; none in what was kept before they were.
	Files []ChangedFile `json:"files,omitempty"`
	At    time.Time     `json:"at"`
}

func approvalFile(root string, issue int) string {
	return filepath.Join(root, filepath.FromSlash(layout.StateDir), "engine", "approvals", strconv.Itoa(issue)+".json")
}

// SaveApprovalRequest keeps what the owner is shown of a lane, in place of
// what was kept before.
func SaveApprovalRequest(root string, r ApprovalRequest) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Dir(approvalFile(root, r.Issue)), strconv.Itoa(r.Issue)+".json", append(data, '\n'))
}

// ReadApprovalRequest is what the owner is shown of a lane; ok is false
// when nothing can be read.
func ReadApprovalRequest(root string, issue int) (r ApprovalRequest, ok bool) {
	data, err := os.ReadFile(approvalFile(root, issue))
	if err != nil || json.Unmarshal(data, &r) != nil || r.Issue != issue {
		return ApprovalRequest{}, false
	}
	return r, true
}

// highRisk says why a change, the pull request's diff, is high risk, as its
// ticket and the project's configuration have it; none when it is not.
func highRisk(root, ticketText, diff string) []guard.RiskReason {
	in := guard.RiskInput{}
	in.Files, in.Deleted = guard.ChangeOf(diff)
	if block, found, err := ticket.Parse(ticketText); err == nil && found {
		in.TicketRisk = block.Risk
	}
	if meta, err := worker.ReadTicketMetadata(ticketText); err == nil {
		in.Release = meta.Release
	}
	if cfg, err := config.Load(root); err == nil {
		in.Paths, in.DeleteThreshold = cfg.Guardrails.HighRisk.Paths, cfg.Guardrails.HighRisk.DeleteThreshold
	}
	return guard.HighRisk(in)
}

// The starts of the note of a lane that waits for its owner's approval:
// its risk, or, where the moderator alone holds it, no risk at all.
const (
	riskyNote = "high risk: "
	heldNote  = "waits for its owner: "
)

// riskNote says the reasons in a line, for the lane.
func riskNote(reasons []guard.RiskReason) string {
	said := make([]string, len(reasons))
	for i, r := range reasons {
		said[i] = r.Reason
		if len(r.Files) > 0 {
			files := r.Files
			more := ""
			if len(files) > 3 {
				files, more = files[:3], fmt.Sprintf(" and %d more", len(r.Files)-3)
			}
			said[i] += " (" + strings.Join(files, ", ") + more + ")"
		}
	}
	start := heldNote
	for _, r := range reasons {
		if r.Rule != ModerationHeld {
			start = riskyNote
		}
	}
	return start + strings.Join(said, "; ")
}

// approvalComment is what the engine says on the issue of a lane that waits
// for its owner's approval.
// The reasons are those the review kept for the owner; without them, the
// lane's note says them.
func approvalComment(l Lane, reasons []guard.RiskReason, names config.Labels) string {
	// Why it waits, in a line: its risk, what the moderator pointed at, or
	// both. Without the reasons the review kept, it is its risk.
	risky, moderated := len(reasons) == 0, false
	for _, r := range reasons {
		if r.Rule == ModerationHeld {
			moderated = true
		} else {
			risky = true
		}
	}
	why := "但它是高風險的改動"
	switch {
	case moderated && risky:
		why = "但它是高風險的改動，內容審核也在它新增的產品內容裡標出了東西"
	case moderated:
		why = "但內容審核在它新增的產品內容裡標出了東西，要你看過才合併"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## AWK：這張工單要你核可才會合併\n\nPR #%d 審查通過了，%s：\n\n", l.PR, why)
	if len(reasons) > 0 {
		for _, r := range reasons {
			fmt.Fprintf(&b, "- %s\n", riskWords(r))
		}
	} else {
		for _, line := range strings.Split(strings.TrimPrefix(strings.TrimPrefix(l.Note, riskyNote), heldNote), "; ") {
			if line != "" {
				fmt.Fprintf(&b, "- %s\n", line)
			}
		}
	}
	fmt.Fprintf(&b, "\n核可：在工作台（`awkit ui`）打開這張工單按「核可」，或在終端機執行 `awkit lane approve %d`，它就進合併佇列。\n", l.Issue)
	fmt.Fprintf(&b, "退回：在工作台按「退回」寫要改什麼，或執行 `awkit lane reject %d --note \"要改什麼\"`，你寫的說明會交給下一次的執行者。\n\n", l.Issue)
	fmt.Fprintf(&b, "拿掉 `%s` 標籤不算核可。細節在這台電腦的 `awkit events --issue %d`。", names.NeedsHumanReview, l.Issue)
	return b.String()
}

// ownerReasons is why the change of a lane that waits for approval is high
// risk, as the review kept it for the owner: none when what was kept is of
// another pull request, or nothing was.
func ownerReasons(root string, l Lane) []guard.RiskReason {
	if req, ok := ReadApprovalRequest(root, l.Issue); ok && req.PR == l.PR {
		return req.Reasons
	}
	return nil
}

// riskRuleWords says each high-risk rule for the owner, by its id after the
// rules' version. A rule not here keeps its own reason.
var riskRuleWords = map[string]string{
	guard.RiskTicket:     "工單寫了風險高（`risk: high`）",
	guard.RiskRelease:    "要合併到發版分支（`release: true`）",
	guard.RiskMigration:  "改到資料庫的 migration",
	guard.RiskCIBuild:    "改到建置、測試、發版或容器的設定",
	guard.RiskDependency: "改到專案用到的套件或鎖定的版本",
	guard.RiskAuth:       "改到登入、權限或加密相關的程式",
	guard.RiskProject:    "改到專案在 `guardrails.high_risk.paths` 設為高風險的路徑",
	// Not a high-risk rule: the moderator pointed at what the change adds.
	ModerationHeld: "內容審核在它新增的產品內容裡標出了要你看的地方",
}

// riskWords says one reason a change is high risk, with the files it found.
func riskWords(r guard.RiskReason) string {
	id := strings.TrimPrefix(r.Rule, guard.RiskVersion+"#")
	// A rule of another version keeps its prefix, and so its own reason.
	said, known := riskRuleWords[id]
	if !known {
		said = r.Reason
	}
	var places int
	if id == ModerationHeld {
		if _, err := fmt.Sscanf(r.Reason, "the moderator pointed at %d place", &places); err == nil {
			said = fmt.Sprintf("內容審核在它新增的產品內容裡標出了 %d 處要你看（原文在這台電腦的工作台上，不貼在這裡）", places)
		}
	}
	var deleted, threshold int
	if id == guard.RiskDeletion {
		if _, err := fmt.Sscanf(r.Reason, "it deletes %d files, more than %d", &deleted, &threshold); err == nil {
			said = fmt.Sprintf("刪掉 %d 個檔案，超過 %d 個", deleted, threshold)
		}
	}
	if len(r.Files) == 0 {
		return said
	}
	files := r.Files
	more := ""
	if len(files) > 5 {
		files, more = files[:5], fmt.Sprintf(" 等 %d 個", len(r.Files))
	}
	return said + "：`" + strings.Join(files, "`、`") + "`" + more
}

// Command kinds of the owner's gate.
const (
	// CommandApprove approves the change of a lane that waits for it.
	CommandApprove = "approve"
	// CommandReject returns it to its implementer, with the owner's reason
	// (Args["note"]).
	CommandReject = "reject"
)

// approval answers an approval or a return of a lane: what became of it, and
// why. A lane that does not wait for approval is not moved.
func (e *Engine) approval(ctx context.Context, c Command) (result, reason string) {
	l := e.Journal.Lane(c.Issue)
	if c.Issue == 0 || l == nil {
		return Rejected, fmt.Sprintf("#%d has no lane", c.Issue)
	}
	if l.State != AwaitingApproval {
		return Rejected, fmt.Sprintf("#%d is %s: only a lane that waits for approval is approved or returned", c.Issue, show(l.State))
	}
	by := c.By
	if by == "" {
		by = "the owner"
	}
	t := Transition{Issue: l.Issue, From: AwaitingApproval, At: e.clock()}
	if c.Kind == CommandApprove {
		t.To, t.Cause, t.Note = Queued, CauseOwnerApproved, "approved by "+by
		reason = "it goes to the merge queue"
	} else {
		note := strings.TrimSpace(c.Args["note"])
		if err := lanenote.Add(e.Root, l.Issue, lanenote.Note{At: e.clock(), Kind: lanenote.Returned, By: by, Text: note}); err != nil {
			return Rejected, "the reason could not be kept: " + err.Error()
		}
		t.To, t.Cause, t.Note = Rework, CauseOwnerReturned, "returned by "+by
		reason = "it goes back to its implementer"
		if note != "" {
			reason += ", with the reason"
		}
	}
	if _, err := e.record(ctx, t, true); err != nil {
		return Rejected, err.Error()
	}
	return Applied, reason
}
