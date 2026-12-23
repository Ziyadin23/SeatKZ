package telegram

import (
	"encoding/hex"
	"errors"
	"slices"
	"strings"
)

// Action is what pressing a button asks for.
type Action string

const (
	// ActionCancel asks whether to give up the seat for an event, or the place
	// in line. It is what "I can't come" sends.
	ActionCancel Action = "cancel"

	ActionOpen     Action = "open"
	ActionRegister Action = "register"
	ActionTicket   Action = "ticket"

	// The answers to ActionCancel's question. A seat and a place in line are
	// given up by different actions, so that an old "Leave the line" never
	// takes away a seat that came up later.
	ActionGiveUp Action = "giveup"
	ActionLeave  Action = "leave"
	ActionKeep   Action = "keep"
)

// A new action needs a constant above and a place in this list. Telegram allows
// 64 bytes of button data and an id takes 33, which leaves 31 for the name.
var actions = []Action{
	ActionCancel, ActionOpen, ActionRegister, ActionTicket, ActionGiveUp, ActionLeave, ActionKeep,
}

var (
	errAction     = errors.New("telegram: unknown button action")
	errEventID    = errors.New("telegram: event id is not a UUID")
	errButtonData = errors.New("telegram: not button data of ours")
)

// ButtonData packs an action and an event id into a button's callback data:
// "<action>:<32 hex digits>".
func ButtonData(action Action, eventID string) (string, error) {
	if !slices.Contains(actions, action) {
		return "", errAction
	}
	id := strings.ToLower(eventID)
	if len(id) == 36 && id[8] == '-' && id[13] == '-' && id[18] == '-' && id[23] == '-' {
		id = id[:8] + id[9:13] + id[14:18] + id[19:23] + id[24:]
	}
	if !isHexID(id) {
		return "", errEventID
	}
	return string(action) + ":" + id, nil
}

// ParseButtonData reverses ButtonData and returns the id in the usual dashed
// form. It accepts exactly what ButtonData produces: callback data comes from
// the client and can be anything.
func ParseButtonData(data string) (Action, string, error) {
	name, id, ok := strings.Cut(data, ":")
	if !ok || !slices.Contains(actions, Action(name)) || !isHexID(id) {
		return "", "", errButtonData
	}
	dashed := id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
	return Action(name), dashed, nil
}

// isHexID reports whether s is 32 lower-case hex digits.
func isHexID(s string) bool {
	if len(s) != 32 || s != strings.ToLower(s) {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}
