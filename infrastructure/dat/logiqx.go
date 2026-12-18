package dat

import (
	"bufio"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	datdomain "github.com/lcmps/retroxide/domain/dat"
)

func parseLogiqx(reader *bufio.Reader, visit Visit) (datdomain.Header, error) {
	decoder := xml.NewDecoder(reader)
	counter := &counter{visit: visit}
	var (
		header   datdomain.Header
		depth    int
		inHeader bool
		game     *pendingGame
		field    string
		text     strings.Builder
		rooted   bool
	)
	attribute := func(element xml.StartElement, name string) string {
		for _, attr := range element.Attr {
			if attr.Name.Local == name {
				return attr.Value
			}
		}
		return ""
	}
	for {
		raw, err := decoder.Token()
		if err == io.EOF {
			if depth != 0 || !rooted {
				return header, errors.New("the DAT is incomplete: it ends inside an element")
			}
			break
		}
		if err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) {
				return header, errors.New("the DAT is incomplete: it ends inside an element")
			}
			return header, fmt.Errorf("the DAT is not valid XML: %w", err)
		}
		switch element := raw.(type) {
		case xml.StartElement:
			depth++
			rooted = true
			if depth > maxDepth {
				return header, fmt.Errorf("the DAT nests elements more than %d deep", maxDepth)
			}
			name := element.Name.Local
			switch {
			case name == "header" && game == nil:
				inHeader = true
			case (name == "game" || name == "machine") && game == nil:
				game = &pendingGame{name: attribute(element, "name"), parent: attribute(element, "cloneof")}
			case name == "rom" && game != nil:
				entry, ok, err := newEntry(attribute(element, "name"), attribute(element, "size"), attribute(element, "crc"),
					attribute(element, "md5"), attribute(element, "sha1"), attribute(element, "status"))
				if err != nil {
					return header, err
				}
				if ok {
					game.entries = append(game.entries, entry)
				}
				game.addSerial(attribute(element, "serial"))
			case inHeader || (game != nil && (name == "region" || name == "serial")):
				field = name
				text.Reset()
			}
		case xml.CharData:
			if field != "" && text.Len() < maxToken {
				text.Write(element)
			}
		case xml.EndElement:
			depth--
			name := element.Name.Local
			switch {
			case field != "" && name == field:
				value := strings.TrimSpace(text.String())
				if game != nil && field == "serial" {
					game.addSerial(value)
				} else if game != nil {
					game.region = value
				} else {
					switch field {
					case "name":
						header.Name = value
					case "description":
						header.Description = value
					case "version":
						header.Version = value
					case "homepage", "url":
						if header.Homepage == "" {
							header.Homepage = value
						}
					}
				}
				field = ""
			case name == "header":
				inHeader = false
			case (name == "game" || name == "machine") && game != nil:
				if err := counter.add(*game); err != nil {
					return header, err
				}
				game = nil
			}
		}
	}
	return header, counter.finish()
}
