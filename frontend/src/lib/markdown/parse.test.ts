import { describe, expect, it } from "vitest";
import { parseMarkdown } from "./parse.js";

describe("parseMarkdown", () => {
  it("reads headings, paragraphs and emphasis", () => {
    expect(
      parseMarkdown("## Hitman\n\nStep into *Agent 47*,\nwith **style**."),
    ).toEqual([
      {
        kind: "heading",
        level: 2,
        children: [{ kind: "text", text: "Hitman" }],
      },
      {
        kind: "paragraph",
        children: [
          { kind: "text", text: "Step into " },
          { kind: "em", children: [{ kind: "text", text: "Agent 47" }] },
          { kind: "text", text: "," },
          { kind: "text", text: " " },
          { kind: "text", text: "with " },
          { kind: "strong", children: [{ kind: "text", text: "style" }] },
          { kind: "text", text: "." },
        ],
      },
    ]);
  });

  it("reads bullet and numbered lists", () => {
    expect(parseMarkdown("- one\n- two\n\n3. three\n4. four")).toEqual([
      {
        kind: "list",
        ordered: false,
        start: 1,
        items: [
          [{ kind: "text", text: "one" }],
          [{ kind: "text", text: "two" }],
        ],
      },
      {
        kind: "list",
        ordered: true,
        start: 3,
        items: [
          [{ kind: "text", text: "three" }],
          [{ kind: "text", text: "four" }],
        ],
      },
    ]);
  });

  it("links only to web and mail addresses", () => {
    expect(
      parseMarkdown("[site](https://example.com) [bad](javascript:void)"),
    ).toEqual([
      {
        kind: "paragraph",
        children: [
          {
            kind: "link",
            href: "https://example.com",
            children: [{ kind: "text", text: "site" }],
          },
          { kind: "text", text: " " },
          { kind: "text", text: "bad" },
        ],
      },
    ]);
  });

  it("keeps underscores inside words, escapes and code as written", () => {
    expect(parseMarkdown("snake_case_name \\*not\\* `a *b*`")).toEqual([
      {
        kind: "paragraph",
        children: [
          { kind: "text", text: "snake_case_name *not* " },
          { kind: "code", text: "a *b*" },
        ],
      },
    ]);
  });

  it("reads quotes, rules, fenced code and <br> breaks", () => {
    expect(parseMarkdown("> quoted\n\n---\n\n```\nx < y\n```\nA<br>B")).toEqual(
      [
        {
          kind: "quote",
          blocks: [
            { kind: "paragraph", children: [{ kind: "text", text: "quoted" }] },
          ],
        },
        { kind: "rule" },
        { kind: "code", text: "x < y" },
        {
          kind: "paragraph",
          children: [
            { kind: "text", text: "A" },
            { kind: "text", text: " " },
            { kind: "text", text: "B" },
          ],
        },
      ],
    );
  });
});
