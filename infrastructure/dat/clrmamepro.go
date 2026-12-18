package dat

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	datdomain "github.com/lcmps/retroxide/domain/dat"
)

// errCutShort reports a DAT that ends inside a block.
var errCutShort = errors.New("the DAT is incomplete: it ends inside a block")

type tokenKind int

const (
	tokenOpen tokenKind = iota
	tokenClose
	tokenWord
	tokenString
)

type token struct {
	kind  tokenKind
	value string
}

type tokenizer struct {
	reader *bufio.Reader
}

func (tokens *tokenizer) next() (token, error) {
	for {
		char, _, err := tokens.reader.ReadRune()
		if err != nil {
			return token{}, err
		}
		switch char {
		case ' ', '\t', '\r', '\n', 0xFEFF:
			continue
		case '(':
			return token{kind: tokenOpen}, nil
		case ')':
			return token{kind: tokenClose}, nil
		case '"':
			return tokens.quoted()
		default:
			return tokens.word(char)
		}
	}
}

func (tokens *tokenizer) quoted() (token, error) {
	var text strings.Builder
	for {
		char, _, err := tokens.reader.ReadRune()
		if err != nil {
			return token{}, errCutShort
		}
		switch char {
		case '"':
			return token{kind: tokenString, value: text.String()}, nil
		case '\\':
			escaped, _, err := tokens.reader.ReadRune()
			if err != nil {
				return token{}, errCutShort
			}
			text.WriteRune(escaped)
		default:
			text.WriteRune(char)
		}
		if text.Len() > maxToken {
			return token{}, errors.New("the DAT has a value too long to be real")
		}
	}
}

func (tokens *tokenizer) word(first rune) (token, error) {
	var text strings.Builder
	text.WriteRune(first)
	for {
		char, _, err := tokens.reader.ReadRune()
		if err == io.EOF {
			return token{kind: tokenWord, value: text.String()}, nil
		}
		if err != nil {
			return token{}, err
		}
		if char == ' ' || char == '\t' || char == '\r' || char == '\n' || char == '(' || char == ')' || char == '"' {
			_ = tokens.reader.UnreadRune()
			return token{kind: tokenWord, value: text.String()}, nil
		}
		text.WriteRune(char)
		if text.Len() > maxToken {
			return token{}, errors.New("the DAT has a value too long to be real")
		}
	}
}

// block is one parenthesised block: its fields, and blocks nested in it, in order.
type block struct {
	fields   map[string]string
	children []child
}

type child struct {
	key   string
	block *block
}

// readBlock reads a block's contents after its opening bracket, up to its closing one.
func (tokens *tokenizer) readBlock(depth int) (*block, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("the DAT nests blocks more than %d deep", maxDepth)
	}
	current := &block{fields: map[string]string{}}
	for {
		key, err := tokens.next()
		if err == io.EOF {
			return nil, errCutShort
		}
		if err != nil {
			return nil, err
		}
		switch key.kind {
		case tokenClose:
			return current, nil
		case tokenOpen:
			return nil, errors.New("the DAT has a block without a name")
		}
		value, err := tokens.next()
		if err == io.EOF {
			return nil, errCutShort
		}
		if err != nil {
			return nil, err
		}
		switch value.kind {
		case tokenOpen:
			nested, err := tokens.readBlock(depth + 1)
			if err != nil {
				return nil, err
			}
			current.children = append(current.children, child{key: strings.ToLower(key.value), block: nested})
		case tokenClose:
			return nil, fmt.Errorf("the DAT has %q without a value", key.value)
		default:
			name := strings.ToLower(key.value)
			if _, ok := current.fields[name]; !ok {
				current.fields[name] = value.value
			}
		}
	}
}

func parseClrmamepro(reader *bufio.Reader, visit Visit) (datdomain.Header, error) {
	tokens := &tokenizer{reader: reader}
	counter := &counter{visit: visit}
	var header datdomain.Header
	for {
		name, err := tokens.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return header, err
		}
		if name.kind != tokenWord {
			return header, errors.New("the DAT is not in a format Retroxide reads")
		}
		open, err := tokens.next()
		if err == io.EOF {
			return header, errCutShort
		}
		if err != nil {
			return header, err
		}
		if open.kind != tokenOpen {
			return header, errors.New("the DAT is not in a format Retroxide reads")
		}
		current, err := tokens.readBlock(1)
		if err != nil {
			return header, err
		}
		switch strings.ToLower(name.value) {
		case "clrmamepro":
			header = datdomain.Header{
				Name: current.fields["name"], Description: current.fields["description"],
				Version: current.fields["version"], Homepage: current.fields["homepage"],
			}
		case "game", "machine":
			game := pendingGame{name: current.fields["name"], parent: current.fields["cloneof"], region: current.fields["region"]}
			game.addSerial(current.fields["serial"])
			for _, nested := range current.children {
				if nested.key != "rom" {
					continue
				}
				fields := nested.block.fields
				entry, ok, err := newEntry(fields["name"], fields["size"], fields["crc"], fields["md5"], fields["sha1"], fields["status"])
				if err != nil {
					return header, err
				}
				if ok {
					game.entries = append(game.entries, entry)
				}
				game.addSerial(fields["serial"])
			}
			if err := counter.add(game); err != nil {
				return header, err
			}
		}
	}
	return header, counter.finish()
}
