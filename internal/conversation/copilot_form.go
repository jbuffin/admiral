package conversation

// A Copilot ask_user form's requestedSchema read into fields, and the line saying why the card can't answer one.

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"slices"
	"strings"
	"sync"
)

type schemaConst struct {
	Const string `json:"const"`
	Title string `json:"title"`
}

type schemaNode struct {
	Type  json.RawMessage `json:"type"`
	Title string          `json:"title"`
	Enum  []string        `json:"enum"`
	OneOf []schemaConst   `json:"oneOf"`
	AnyOf []schemaConst   `json:"anyOf"`
	Items *schemaNode     `json:"items"`
}

// choices is what a string schema offers: its oneOf or anyOf with titles for labels, else its enum.
func (n schemaNode) choices() []Choice {
	var out []Choice
	for _, o := range slices.Concat(n.OneOf, n.AnyOf) {
		out = append(out, Choice{Value: o.Const, Label: cmp.Or(o.Title, o.Const)})
	}
	if out == nil {
		for _, v := range n.Enum {
			out = append(out, Choice{Value: v, Label: v})
		}
	}
	return out
}

func (n schemaNode) typeName() string {
	var s string
	if len(n.Type) > 0 && json.Unmarshal(n.Type, &s) != nil {
		return string(n.Type)
	}
	return s
}

// formField reads one property; kind is its schema type, for the line about a field the card can't fill in.
func formField(name string, raw json.RawMessage, required bool) (f Field, kind string) {
	f = Field{Name: name, Required: required, Kind: FieldUnknown}
	var n schemaNode
	if json.Unmarshal(raw, &n) != nil {
		return f, "unreadable"
	}
	f.Title = n.Title
	kind = n.typeName()
	text := kind == "string" || kind == ""
	switch c := n.choices(); {
	case text && len(c) > 0:
		f.Kind, f.Choices = FieldChoice, c
	case kind == "string":
		f.Kind = FieldText
	case kind == "boolean":
		f.Kind = FieldBoolean
	case kind == "number" || kind == "integer":
		f.Kind, f.Integer = FieldNumber, kind == "integer"
	case kind == "array" && n.Items != nil && n.Items.typeName() != "object" && len(n.Items.choices()) > 0:
		f.Kind, f.Choices = FieldChoices, n.Items.choices()
	}
	return f, cmp.Or(kind, "unspecified")
}

// formFields reads the schema's properties in document order. A schema with no required list needs every field.
func formFields(schema json.RawMessage) (fields []Field, unknown []string) {
	var s struct {
		Properties json.RawMessage `json:"properties"`
		Required   json.RawMessage `json:"required"`
	}
	if json.Unmarshal(schema, &s) != nil {
		return nil, nil
	}
	var required []string
	listed := json.Unmarshal(s.Required, &required) == nil && len(s.Required) > 0 && string(s.Required) != "null"
	dec := json.NewDecoder(bytes.NewReader(s.Properties))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, nil
	}
	for dec.More() {
		t, err := dec.Token()
		name, _ := t.(string)
		var raw json.RawMessage
		if err != nil || dec.Decode(&raw) != nil {
			break
		}
		f, kind := formField(name, raw, !listed || slices.Contains(required, name))
		fields = append(fields, f)
		if f.Kind == FieldUnknown {
			unknown = append(unknown, fmt.Sprintf("field %q has kind %q", cutTo(name, maxFieldName, "…"), cutTo(kind, maxLabel, "…")))
		}
	}
	return fields, unknown
}

// noAnswer is the line a card shows for a question only the terminal can answer.
func noAnswer(why string) string {
	return "Admiral can't answer this from here: " + why
}

var (
	loggedMu sync.Mutex
	logged   = map[string]bool{}
)

// LogUnanswerable writes why a question can only be answered in the terminal, once for each call that asked it.
func LogUnanswerable(toolCallID, why string) {
	k := toolCallID + "\x00" + why
	loggedMu.Lock()
	defer loggedMu.Unlock()
	if logged[k] {
		return
	}
	if len(logged) >= maxPending {
		clear(logged)
	}
	logged[k] = true
	log.Printf("admiral: copilot question %q is unanswerable from the card: %s", toolCallID, strings.TrimPrefix(why, "Admiral can't answer this from here: "))
}

// MaxFormText caps a free string of a form's answer; MaxOtherRunes caps the Other text of a choice.
const (
	MaxFormText   = 4000
	MaxOtherRunes = 500
	maxExactInt   = 1 << 53
	maxFieldName  = 60 // a field name in an error or log line
)

// FormContent types an answer's values against the schema Copilot validates the form by: numbers as numbers, booleans as
// booleans, several choices as an array. A choice value that is one of the field's listed values goes untouched; any other is
// Other text, which oneLine cleans and which is refused over MaxOtherRunes, never cut.
func FormContent(schema json.RawMessage, values map[string]json.RawMessage, oneLine func(string) string) (map[string]any, error) {
	fields, _ := formFields(schema)
	content := map[string]any{}
	for _, f := range fields {
		raw, given := values[f.Name]
		if !given || string(raw) == "null" {
			if f.Required {
				return nil, fmt.Errorf("the form needs a value for %q", f.Name)
			}
			continue
		}
		v, err := formValue(f, raw, oneLine)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", cutTo(f.Name, maxFieldName, "…"), err)
		}
		if v == nil {
			if f.Required {
				return nil, fmt.Errorf("%q: needs a value", cutTo(f.Name, maxFieldName, "…"))
			}
			continue
		}
		content[f.Name] = v
	}
	for name := range values {
		if !slices.ContainsFunc(fields, func(f Field) bool { return f.Name == name }) {
			return nil, fmt.Errorf("the form has no field %q", cutTo(name, maxFieldName, "…"))
		}
	}
	return content, nil
}

// choiceValue is one value of a choice field: a listed value as it is, else Other text cleaned. A blank one is nil.
func choiceValue(f Field, s string, oneLine func(string) string) (any, error) {
	if slices.ContainsFunc(f.Choices, func(c Choice) bool { return c.Value == s }) {
		return s, nil
	}
	if len([]rune(s)) > MaxOtherRunes {
		return nil, fmt.Errorf("takes at most %d characters of Other text", MaxOtherRunes)
	}
	if s = oneLine(s); s == "" {
		return nil, nil
	}
	return s, nil
}

func formValue(f Field, raw json.RawMessage, oneLine func(string) string) (any, error) {
	switch f.Kind {
	case FieldChoice, FieldText:
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return nil, fmt.Errorf("takes a string")
		}
		if f.Kind == FieldChoice {
			return choiceValue(f, s, oneLine)
		}
		if len([]rune(s)) > MaxFormText {
			return nil, fmt.Errorf("takes at most %d characters", MaxFormText)
		}
		return s, nil
	case FieldChoices:
		var list []string
		if json.Unmarshal(raw, &list) != nil {
			return nil, fmt.Errorf("takes a list of strings")
		}
		out := []string{}
		for _, s := range list {
			v, err := choiceValue(f, s, oneLine)
			if err != nil {
				return nil, err
			}
			if v != nil {
				out = append(out, v.(string))
			}
		}
		return out, nil
	case FieldBoolean:
		var b bool
		if json.Unmarshal(raw, &b) != nil {
			return nil, fmt.Errorf("takes true or false")
		}
		return b, nil
	case FieldNumber:
		var n json.Number
		// json.Number reads a quoted number too, which the schema doesn't take.
		if bytes.HasPrefix(bytes.TrimSpace(raw), []byte(`"`)) || json.Unmarshal(raw, &n) != nil {
			return nil, fmt.Errorf("takes a number")
		}
		if !f.Integer {
			if v, err := n.Float64(); err != nil || math.IsInf(v, 0) {
				return nil, fmt.Errorf("takes a number in range")
			}
			return n, nil
		}
		if i, err := n.Int64(); err == nil {
			return i, nil
		}
		v, err := n.Float64()
		if err != nil || v != math.Trunc(v) || math.Abs(v) > maxExactInt {
			return nil, fmt.Errorf("takes a whole number it can send exactly")
		}
		return int64(v), nil
	}
	return nil, fmt.Errorf("is a kind Admiral can't fill in")
}
