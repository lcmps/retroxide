/** The sections of the profile & settings page. */
export type SectionId =
  "account" | "preferences" | "settings" | "storage" | "notifications";

export type SectionGroup = { id: "personal" | "server"; sections: SectionId[] };

/**
 * The sections role may open, grouped as the menu shows them. Everyone can read the server's
 * settings; only administrators change them, or manage storage and notifications.
 */
export function sectionsFor(role: string | undefined): SectionGroup[] {
  return [
    { id: "personal", sections: ["account", "preferences"] },
    {
      id: "server",
      sections:
        role === "admin"
          ? ["settings", "storage", "notifications"]
          : ["settings"],
    },
  ];
}

/** The section requested names, if role may open it; otherwise the first section. */
export function sectionFor(
  requested: string | null,
  role: string | undefined,
): SectionId {
  const allowed = sectionsFor(role).flatMap((group) => group.sections);
  return allowed.find((section) => section === requested) ?? allowed[0];
}
