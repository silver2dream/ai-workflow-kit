package guard

import (
	"context"
	"fmt"
)

// Prepared is the context of a prompt once it went through the input checks.
type Prepared struct {
	// Pieces are the pieces as they go into the prompt: sanitized, with an id
	// each.
	Pieces []Piece
	// Verdicts are what the checks said, the passes left out.
	Verdicts []Verdict
}

// Blocked reports whether a check blocked the prompt.
func (p *Prepared) Blocked() bool { return Blocks(p.Verdicts) }

// Prepare runs the input checks (InputChecks) over the pieces of a prompt,
// in order: every piece must say where it came from and how far it is
// trusted (a piece that does not is a fault of the caller, blocks, and is no
// piece of the prompt); every piece is sanitized; the untrusted ones are
// screened for injection. Pieces get the ids c1, c2, … in order.
func Prepare(pieces []Piece) *Prepared {
	out := &Prepared{}
	checks := InputChecks()
	for i, p := range pieces {
		p.ID = fmt.Sprintf("c%d", i+1)
		found := checks.Run(context.Background(), &Subject{Stage: StageInput, Piece: &p})
		out.Verdicts = append(out.Verdicts, found...)
		if len(found) > 0 && found[len(found)-1].Rule == (provenance{}).Name() {
			continue
		}
		out.Pieces = append(out.Pieces, p)
	}
	return out
}

// ForPiece returns the verdicts about one piece.
func (p *Prepared) ForPiece(id string) []Verdict {
	var out []Verdict
	for _, v := range p.Verdicts {
		if v.Piece == id {
			out = append(out, v)
		}
	}
	return out
}

// SuspiciousVerdicts turns the pieces an agent reported as suspicious into
// verdicts, for the record: an agent that saw an instruction in a data block
// says so, and a person may want to look.
func (p *Prepared) SuspiciousVerdicts(ids []string) []Verdict {
	var out []Verdict
	for _, id := range ids {
		v := Verdict{
			Result: Flag, Class: Security, Stage: StageOutput,
			Rule: RuleAgentReported, Piece: id,
			Reason: "the agent reported that this piece asked it to do something its instructions do not allow",
		}
		for _, piece := range p.Pieces {
			if piece.ID == id {
				v.Source = piece.Source
			}
		}
		out = append(out, v)
	}
	return out
}
