package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// Change sets one setting of the config file. The path names its section and key.
type Change struct {
	Path    []string
	Value   any
	Comment *string // shown after the value, or nil to leave what is there
}

// EditPath is the config file that is in use, or where it belongs when there is none yet.
func EditPath(provided string) (string, error) {
	if provided != "" {
		return provided, nil
	}
	if found := findConfigPath(""); found != "" {
		return found, nil
	}
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "sungrow-manager", "config.yaml"), nil
}

// Edit changes settings in the config file, creating it when needed and keeping its other settings and comments.
func Edit(path string, changes ...Change) error {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target // or the link would be replaced
	} else if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("%s is a link to a file that is not there", path)
	}
	before, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	after, err := edited(before, changes)
	if err != nil {
		return fmt.Errorf("cannot change %s: %w", path, err)
	}
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	var saved Config
	if yaml.Unmarshal(after, &saved) == nil && saved.Daemon.Password != "" {
		mode &= 0o600
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return replace(path, after, mode)
}

// replace swaps the whole file at once, so a failure never leaves half of it.
func replace(path string, content []byte, mode os.FileMode) error {
	draft, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(draft.Name()) // which does nothing once it has been renamed
	_, writeErr := draft.Write(content)
	if err := errors.Join(writeErr, draft.Chmod(mode), draft.Close()); err != nil {
		return err
	}
	return os.Rename(draft.Name(), path)
}

// shortcut: re-encoding drops blank lines and sets the indentation to 2, change the text itself if that matters.
func edited(before []byte, changes []Change) ([]byte, error) {
	var document yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(before))
	if err := decoder.Decode(&document); err != nil && err != io.EOF {
		return nil, err
	}
	if err := decoder.Decode(&yaml.Node{}); err != io.EOF {
		return nil, errors.New("it holds more than one YAML document")
	}
	root, isNew := &yaml.Node{Kind: yaml.MappingNode}, len(document.Content) == 0
	if !isNew {
		root = document.Content[0]
		becomeGroup(root)
	}
	for _, change := range changes {
		if err := set(root, change.Path, change); err != nil {
			return nil, err
		}
	}
	var out bytes.Buffer
	var content any = &document
	if isNew {
		out.Write(before) // which is empty or only has comments
		if len(before) > 0 && !bytes.HasSuffix(before, []byte("\n")) {
			out.WriteByte('\n')
		}
		content = root
	}
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(content); err != nil {
		return nil, err
	}
	return out.Bytes(), yaml.Unmarshal(out.Bytes(), &Config{})
}

func set(section *yaml.Node, path []string, change Change) error {
	if section.Kind != yaml.MappingNode {
		return fmt.Errorf("%q does not belong to a group of settings", path[0])
	}
	section.Style &^= yaml.FlowStyle
	at := -1
	for i := 0; i < len(section.Content); i += 2 {
		if section.Content[i].Value == path[0] {
			at = i + 1
		}
	}
	if at < 0 {
		key, empty := &yaml.Node{Kind: yaml.ScalarNode, Value: path[0]}, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null"}
		section.Content = append(section.Content, key, empty)
		at = len(section.Content) - 1
	}
	old := section.Content[at]
	if len(path) > 1 {
		becomeGroup(old)
		return set(old, path[1:], change)
	}
	var value yaml.Node
	if err := value.Encode(change.Value); err != nil {
		return err
	}
	value.HeadComment, value.LineComment, value.FootComment = old.HeadComment, old.LineComment, old.FootComment
	if change.Comment != nil {
		value.LineComment = *change.Comment
	}
	*old = value
	return nil
}

// becomeGroup lets an empty value hold settings.
func becomeGroup(n *yaml.Node) {
	if n.Tag == "!!null" {
		*n = yaml.Node{Kind: yaml.MappingNode, HeadComment: n.HeadComment, FootComment: n.FootComment}
	}
}
