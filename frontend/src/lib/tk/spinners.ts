export const spinnerFrames: readonly string[] = ["[■□□]", "[□■□]", "[□□■]"];

/** A word typed out one token at a time: "to", "to│ken", "to│ken│izi"… */
export function loaderFrames(tokens: readonly string[]): string[] {
  return tokens.map((_, i) => tokens.slice(0, i + 1).join("│"));
}
