package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/glamboyosa/teeter/internal/project"
)

// watch adds Teeter to the Stop hooks of one agent, in this project only, or
// takes it out again.
func watch(verb string, args []string, out io.Writer) error {
	files := map[string]string{"claude": ".claude/settings.json", "codex": ".codex/hooks.json"}
	if len(args) != 1 || files[args[0]] == "" {
		return fmt.Errorf("name one agent: teeter %s claude, or teeter %s codex", verb, verb)
	}
	found, err := project.Open(".")
	if err != nil {
		return err
	}
	name := files[args[0]]
	path := filepath.Join(found.Root, name)
	before, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	after, err := withHook(before, verb == "watch")
	if err != nil {
		return fmt.Errorf("%s was left alone: %w", name, err)
	}
	if after == nil {
		fmt.Fprintf(out, "Nothing to do in %s.\n", name)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, after, 0o644); err != nil {
		return err
	}
	if verb == "unwatch" {
		fmt.Fprintf(out, "Took Teeter out of %s.\n", name)
		return nil
	}
	fmt.Fprintf(out, "Added Teeter to %s. It checks the change each time the agent finishes in this project.\n", name)
	if args[0] == "codex" {
		fmt.Fprintln(out, "Codex asks before it runs a new hook: type /hooks in Codex and trust this one.")
	}
	return nil
}

// field is one entry of a JSON object. Settings are kept as a list of them,
// because a map would lose the order a person wrote them in.
type field struct {
	name  string
	value json.RawMessage
}

const hookCommand = "teeter hook"

// withHook adds the Stop hook to an agent's settings, or takes it out. It
// returns nil when there is nothing to change.
func withHook(settings []byte, isWanted bool) ([]byte, error) {
	if len(bytes.TrimSpace(settings)) == 0 {
		settings = []byte("{}")
	}
	top, err := fieldsOf(settings)
	if err != nil {
		return nil, err
	}
	hooks, err := fieldsOf(valueOf(top, "hooks", "{}"))
	if err != nil {
		return nil, err
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(valueOf(hooks, "Stop", "[]"), &entries); err != nil {
		return nil, err
	}
	isOurs := func(entry json.RawMessage) bool { return bytes.Contains(entry, []byte(hookCommand)) }
	if slices.ContainsFunc(entries, isOurs) == isWanted {
		return nil, nil
	}
	if isWanted {
		entries = append(entries, json.RawMessage(`{"hooks":[{"type":"command","command":"`+hookCommand+`","timeout":120}]}`))
	} else {
		var others []json.RawMessage
		for _, entry := range entries {
			if !isOurs(entry) {
				others = append(others, entry)
				continue
			}
			// A person may have put their own hooks in the same entry.
			parts, err := fieldsOf(entry)
			if err != nil {
				return nil, err
			}
			var commands []json.RawMessage
			if err := json.Unmarshal(valueOf(parts, "hooks", "[]"), &commands); err != nil {
				return nil, err
			}
			commands = slices.DeleteFunc(commands, isOurs)
			if len(commands) > 0 {
				others = append(others, toObject(with(parts, "hooks", toArray(commands))))
			}
		}
		entries = others
	}
	joined := toObject(with(top, "hooks", toObject(with(hooks, "Stop", toArray(entries)))))
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, joined, "", "  "); err != nil {
		return nil, err
	}
	pretty.WriteByte('\n')
	return pretty.Bytes(), nil
}

func toArray(values []json.RawMessage) json.RawMessage {
	return slices.Concat([]byte("["), bytes.Join(bytesOf(values), []byte(",")), []byte("]"))
}

func bytesOf(values []json.RawMessage) [][]byte {
	raw := make([][]byte, len(values))
	for i, value := range values {
		raw[i] = value
	}
	return raw
}

func fieldsOf(object []byte) ([]field, error) {
	if !json.Valid(object) || bytes.TrimSpace(object)[0] != '{' {
		return nil, errors.New("it is not a plain JSON object")
	}
	decoder := json.NewDecoder(bytes.NewReader(object))
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	var fields []field
	for decoder.More() {
		name, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		fields = append(fields, field{name.(string), value})
	}
	return fields, nil
}

func valueOf(fields []field, name, missing string) json.RawMessage {
	for _, one := range fields {
		if one.name == name {
			return one.value
		}
	}
	return json.RawMessage(missing)
}

func with(fields []field, name string, value json.RawMessage) []field {
	for i := range fields {
		if fields[i].name == name {
			fields[i].value = value
			return fields
		}
	}
	return append(fields, field{name, value})
}

func toObject(fields []field) json.RawMessage {
	var object bytes.Buffer
	object.WriteByte('{')
	for i, one := range fields {
		if i > 0 {
			object.WriteByte(',')
		}
		// A string always turns into JSON.
		name, _ := json.Marshal(one.name)
		object.Write(name)
		object.WriteByte(':')
		object.Write(one.value)
	}
	object.WriteByte('}')
	return object.Bytes()
}
