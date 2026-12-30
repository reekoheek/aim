package config

import (
	"fmt"
	"time"

	"gopkg.in/yaml.v3"
)

const nullTag = "!!null"

type oneOrMany []string

func (v *oneOrMany) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.SequenceNode {
		node = &yaml.Node{Kind: yaml.SequenceNode, Line: node.Line, Content: []*yaml.Node{node}}
	}
	values, err := scalarItems(node)
	*v = values
	return err
}

type textList []string

func (v *textList) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.SequenceNode {
		return fmt.Errorf("line %d: value must be a list such as [a, b]", node.Line)
	}
	values, err := scalarItems(node)
	*v = values
	return err
}

func scalarItems(list *yaml.Node) ([]string, error) {
	values := make([]string, 0, len(list.Content))
	for _, item := range list.Content {
		item = dereference(item)
		switch {
		case item.Kind == yaml.MappingNode && len(item.Content) > 0:
			return nil, fmt.Errorf("line %d: list item must be plain text, quote placeholders such as \"{%s}\"", item.Line, item.Content[0].Value)
		case item.Kind != yaml.ScalarNode:
			return nil, fmt.Errorf("line %d: list item must be plain text", item.Line)
		case item.ShortTag() == nullTag:
			return nil, fmt.Errorf("line %d: list item is empty, quote it if %q is meant literally", item.Line, item.Value)
		}
		values = append(values, item.Value)
	}
	return values, nil
}

func dereference(node *yaml.Node) *yaml.Node {
	if node.Kind == yaml.AliasNode {
		return node.Alias
	}
	return node
}

type duration time.Duration

func (d *duration) UnmarshalYAML(node *yaml.Node) error {
	parsed, err := time.ParseDuration(node.Value)
	if err != nil {
		return fmt.Errorf("line %d: %q is not a duration, use a unit such as 1h or 30m", node.Line, node.Value)
	}
	*d = duration(parsed)
	return nil
}
