import { describe, expect, it } from "vitest";
import { sectionFor, sectionsFor } from "./sections.js";

describe("profile sections", () => {
  it("offers storage and notifications to administrators only", () => {
    const sections = (role: string) =>
      sectionsFor(role).flatMap((group) => group.sections);
    expect(sections("admin")).toEqual([
      "account",
      "preferences",
      "settings",
      "storage",
      "notifications",
    ]);
    expect(sections("user")).toEqual(["account", "preferences", "settings"]);
  });

  it("opens the section asked for when allowed, and the account otherwise", () => {
    expect(sectionFor("storage", "admin")).toBe("storage");
    expect(sectionFor("storage", "user")).toBe("account");
    expect(sectionFor("nonsense", "admin")).toBe("account");
    expect(sectionFor(null, undefined)).toBe("account");
  });
});
