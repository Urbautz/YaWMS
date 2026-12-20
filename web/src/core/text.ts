// Text helpers shared by components.

/** Lowercase, without accents, for matching typed text ("muenchen" ≠, "munchen" = "München"). */
export function fold(s: string): string {
  return s.normalize("NFD").replace(/\p{Diacritic}/gu, "").toLowerCase();
}

/** Whether every word of query occurs in one of texts (ignoring case and accents). */
export function matchesAll(query: string, ...texts: string[]): boolean {
  const words = fold(query).split(/\s+/).filter(Boolean);
  const hay = fold(texts.join(" "));
  return words.every((w) => hay.includes(w));
}
