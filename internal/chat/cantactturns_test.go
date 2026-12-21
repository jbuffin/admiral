package chat

import (
	"strings"
	"testing"
)

func TestTheReportScoutGroupAndShipMessageTurnsSayToAskThroughAskQuestion(t *testing.T) {
	t.Parallel()
	card := scoutCard("scout-a", ShipSailedOff)
	for name, text := range map[string]string{
		"report":       ReportTurnText(card, "launch words", "done", true),
		"scout group":  ScoutGroupTurnText(card, []ScoutReport{report(card, "find the leak", true)}),
		"ship message": shipMessageTurnText("m-1", "Calm Otter", "calm-otter", "hello"),
	} {
		if !strings.Contains(text, "ask_question") {
			t.Errorf("%s turn text does not mention ask_question:\n%s", name, text)
		}
		if strings.Contains(text, "in plain text") {
			t.Errorf("%s turn text still sends a follow-up offer to plain text:\n%s", name, text)
		}
	}
}
