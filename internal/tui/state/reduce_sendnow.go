package state

// turn.send_now (ephemeral) announces, before the cancel, that send now
// is cancelling the running turn (outcome fell_back_to_cancel or
// stopped_for_commands). The turn is marked interrupted_by send_now at
// once, so a tool call cut by that cancel shows `⎿  Interrupted` alone,
// as in Claude Code, instead of the question until turn.cancelled
// arrives with the same mark.
func init() { Register("turn.send_now", reduceSendNow) }

func reduceSendNow(s *Session, e Event) Change {
	var p struct {
		TurnID  string `json:"turn_id"`
		Outcome string `json:"outcome"`
	}
	_ = e.Decode(&p)
	if p.Outcome != "fell_back_to_cancel" && p.Outcome != "stopped_for_commands" {
		return Change{}
	}
	t := s.Turn(p.TurnID)
	if t == nil || t.CutBySendNow() {
		return Change{}
	}
	if t.Metadata == nil {
		t.Metadata = map[string]string{}
	}
	t.Metadata[MetaInterruptedBy] = InterruptedBySendNow
	return Change{Turns: true}
}
