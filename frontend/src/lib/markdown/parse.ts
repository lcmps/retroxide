/**
 * Reads the Markdown that game descriptions arrive in: headings, paragraphs, lists, quotes, code,
 * rules, emphasis and links. It returns a tree for Markdown.svelte to show as elements, so the
 * text is never read as HTML.
 */

export type Inline =
  | { kind: "text"; text: string }
  | { kind: "code"; text: string }
  | { kind: "break" }
  | { kind: "strong" | "em" | "del"; children: Inline[] }
  | { kind: "link"; href: string; children: Inline[] };

export type Block =
  | { kind: "heading"; level: number; children: Inline[] }
  | { kind: "paragraph"; children: Inline[] }
  | { kind: "list"; ordered: boolean; start: number; items: Inline[][] }
  | { kind: "quote"; blocks: Block[] }
  | { kind: "code"; text: string }
  | { kind: "rule" };

const HEADING = /^(#{1,6})(?:[ \t]+(.*?))?[ \t]*#*[ \t]*$/;
const BULLET = /^[ \t]{0,3}[-*+][ \t]+(.*)$/;
const NUMBER = /^[ \t]{0,3}(\d{1,9})[.)][ \t]+(.*)$/;
const RULE = /^[ \t]{0,3}(?:(?:-[ \t]*){3,}|(?:\*[ \t]*){3,}|(?:_[ \t]*){3,})$/;
const FENCE = /^[ \t]{0,3}(```|~~~)/;
const QUOTE = /^[ \t]{0,3}>[ \t]?(.*)$/;

/** Parses source into blocks; blank text gives none. */
export function parseMarkdown(source: string): Block[] {
  return blocks(
    source
      .replace(/\r\n?/g, "\n")
      .replace(/<br\s*\/?>/gi, "\n")
      .split("\n"),
  );
}

const isBlank = (line: string) => line.trim() === "";
const startsBlock = (line: string) =>
  [HEADING, BULLET, NUMBER, RULE, FENCE, QUOTE].some((pattern) =>
    pattern.test(line),
  );

function blocks(lines: string[]): Block[] {
  const out: Block[] = [];
  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    let match: RegExpMatchArray | null;
    if (isBlank(line)) {
      i++;
    } else if ((match = line.match(FENCE))) {
      const code: string[] = [];
      for (i++; i < lines.length && !lines[i].trim().startsWith(match[1]); i++)
        code.push(lines[i]);
      out.push({ kind: "code", text: code.join("\n") });
      i++;
    } else if ((match = line.match(HEADING))) {
      out.push({
        kind: "heading",
        level: match[1].length,
        children: inline(match[2] ?? ""),
      });
      i++;
    } else if (RULE.test(line)) {
      out.push({ kind: "rule" });
      i++;
    } else if (QUOTE.test(line)) {
      const quoted: string[] = [];
      for (; i < lines.length && (match = lines[i].match(QUOTE)); i++)
        quoted.push(match[1]);
      out.push({ kind: "quote", blocks: blocks(quoted) });
    } else if (BULLET.test(line) || NUMBER.test(line)) {
      const ordered = !BULLET.test(line);
      const item = ordered ? NUMBER : BULLET;
      const list: Block & { kind: "list" } = {
        kind: "list",
        ordered,
        start: ordered ? Number(line.match(NUMBER)![1]) : 1,
        items: [],
      };
      while (i < lines.length && (match = lines[i].match(item))) {
        const text = [match[match.length - 1]];
        // Indented lines, and plain lines straight after, continue the item.
        for (
          i++;
          i < lines.length &&
          !isBlank(lines[i]) &&
          !item.test(lines[i]) &&
          (/^[ \t]/.test(lines[i]) || !startsBlock(lines[i]));
          i++
        ) {
          text.push(lines[i]);
        }
        list.items.push(inlineLines(text));
        // A blank line between two items keeps the list going.
        if (
          i + 1 < lines.length &&
          isBlank(lines[i]) &&
          item.test(lines[i + 1])
        )
          i++;
      }
      out.push(list);
    } else {
      const text: string[] = [];
      for (
        ;
        i < lines.length &&
        !isBlank(lines[i]) &&
        !(text.length && startsBlock(lines[i]));
        i++
      )
        text.push(lines[i]);
      out.push({ kind: "paragraph", children: inlineLines(text) });
    }
  }
  return out;
}

/** Joins a block's lines: one ending in two spaces or a backslash breaks there; others run on. */
function inlineLines(lines: string[]): Inline[] {
  return lines.flatMap((line, n) => {
    const hard = / {2}$|\\$/.test(line);
    const parts = inline(line.trim().replace(/\\$/, ""));
    if (n === lines.length - 1) return parts;
    return [
      ...parts,
      hard ? { kind: "break" as const } : { kind: "text" as const, text: " " },
    ];
  });
}

const EMPHASIS: [mark: string, kind: "strong" | "em" | "del"][] = [
  ["**", "strong"],
  ["__", "strong"],
  ["~~", "del"],
  ["*", "em"],
  ["_", "em"],
];
const isWord = (c: string | undefined) => !!c && /[\p{L}\p{N}]/u.test(c);
const isSpace = (c: string | undefined) => !c || /\s/.test(c);

/** Reads a run of text: escapes, code spans, links and emphasis. */
function inline(text: string): Inline[] {
  const out: Inline[] = [];
  let plain = "";
  const push = (node: Inline) => {
    if (plain) out.push({ kind: "text", text: plain });
    plain = "";
    out.push(node);
  };
  let i = 0;
  while (i < text.length) {
    const c = text[i];
    const rest = text.slice(i);
    let match: RegExpMatchArray | null;
    if (c === "\\" && /[\\`*_{}[\]()#+\-.!~<>|]/.test(text[i + 1] ?? "")) {
      plain += text[i + 1];
      i += 2;
    } else if ((match = rest.match(/^(`+)([\s\S]*?[^`])\1(?!`)/))) {
      push({ kind: "code", text: match[2].trim() });
      i += match[0].length;
    } else if (
      c === "[" &&
      (match = rest.match(
        /^\[((?:\\.|[^\]\\])*)\]\(\s*<?([^\s)>]*)>?(?:\s+"[^"]*")?\s*\)/,
      ))
    ) {
      const children = inline(match[1]);
      if (/^(https?:\/\/|mailto:)./i.test(match[2]))
        push({ kind: "link", href: match[2], children });
      else children.forEach(push);
      i += match[0].length;
    } else if (
      c === "<" &&
      (match = rest.match(/^<((?:https?:\/\/|mailto:)[^\s<>]+)>/i))
    ) {
      push({
        kind: "link",
        href: match[1],
        children: [{ kind: "text", text: match[1] }],
      });
      i += match[0].length;
    } else {
      const found = emphasis(text, i);
      if (found) {
        push({ kind: found.kind, children: inline(found.inner) });
        i = found.end;
      } else {
        plain += c;
        i++;
      }
    }
  }
  if (plain) out.push({ kind: "text", text: plain });
  return out;
}

/** Emphasis opening at text[i]: what it holds, its kind, and where it ends. */
function emphasis(
  text: string,
  i: number,
): { inner: string; kind: "strong" | "em" | "del"; end: number } | null {
  for (const [mark, kind] of EMPHASIS) {
    if (!text.startsWith(mark, i)) continue;
    const start = i + mark.length;
    // An opening mark leans on the text after it; an underscore inside a word is a letter.
    if (isSpace(text[start]) || (mark[0] === "_" && isWord(text[i - 1])))
      continue;
    for (
      let end = text.indexOf(mark, start + 1);
      end >= 0;
      end = text.indexOf(mark, end + 1)
    ) {
      const after = end + mark.length;
      if (isSpace(text[end - 1])) continue;
      if (mark[0] === "_" && isWord(text[after])) continue;
      // A single mark must not close on half of a double one.
      if (mark.length === 1 && text[after] === mark) {
        end++;
        continue;
      }
      return { inner: text.slice(start, end), kind, end: after };
    }
  }
  return null;
}
