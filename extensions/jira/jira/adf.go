package jira

import (
	"errors"
	"strings"
)

// Node is a part of a text in the Atlassian Document Format.
type Node struct {
	Type    string `json:"type"`
	Version int    `json:"version,omitempty"`
	Text    string `json:"text,omitempty"`
	Attrs   *Attrs `json:"attrs,omitempty"`
	Marks   []Mark `json:"marks,omitempty"`
	Content []Node `json:"content,omitempty"`
}

// Attrs are the attributes this service reads or writes.
type Attrs struct {
	ID   string `json:"id,omitempty"`
	Text string `json:"text,omitempty"`
	Href string `json:"href,omitempty"`
}

// Mark is how a text looks; here only links.
type Mark struct {
	Type  string `json:"type"`
	Attrs *Attrs `json:"attrs,omitempty"`
}

// A mention becomes the account ID between these two. They are private characters, which no field may have, so
// nobody can type a mention that Jira did not make.
const (
	MentionStart = ""
	MentionEnd   = ""
)

var errNotPlain = errors.New("only text, line breaks and mentions are understood here")

// Lines is the text of a document, line by line, without the empty ones. It fails on tables, pictures and whatever
// else is no text.
func Lines(doc Node) ([]string, error) {
	var b strings.Builder
	if err := write(&b, doc); err != nil {
		return nil, err
	}
	var lines []string
	for line := range strings.SplitSeq(b.String(), "\n") {
		if line = strings.TrimSpace(strings.ReplaceAll(line, " ", " ")); line != "" {
			lines = append(lines, line)
		}
	}
	return lines, nil
}

func write(b *strings.Builder, n Node) error {
	switch n.Type {
	case "text":
		if strings.ContainsAny(n.Text, MentionStart+MentionEnd) {
			return errNotPlain
		}
		b.WriteString(n.Text)
	case "mention":
		if n.Attrs == nil || n.Attrs.ID == "" {
			return errNotPlain
		}
		b.WriteString(MentionStart + n.Attrs.ID + MentionEnd)
	case "hardBreak":
		b.WriteString("\n")
	case "doc", "paragraph", "codeBlock":
		for _, child := range n.Content {
			if err := write(b, child); err != nil {
				return err
			}
		}
		b.WriteString("\n")
	default:
		return errNotPlain
	}
	return nil
}

// Document joins paragraphs.
func Document(blocks ...Node) Node { return Node{Type: "doc", Version: 1, Content: blocks} }

// Paragraph joins texts, links and mentions.
func Paragraph(parts ...Node) Node { return Node{Type: "paragraph", Content: parts} }

// Text is shown as it is: Jira finds no markup in it.
func Text(text string) Node { return Node{Type: "text", Text: text} }

// Link is a text that leads somewhere.
func Link(text, href string) Node {
	return Node{Type: "text", Text: text, Marks: []Mark{{Type: "link", Attrs: &Attrs{Href: href}}}}
}

// Mention names an account.
func Mention(account string) Node { return Node{Type: "mention", Attrs: &Attrs{ID: account}} }

// Code is a block that keeps its lines.
func Code(text string) Node { return Node{Type: "codeBlock", Content: []Node{Text(text)}} }
