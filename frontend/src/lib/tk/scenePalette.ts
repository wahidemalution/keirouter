import type { Palette } from "ascii-things";

/** The page colours a scene is drawn with, as hex. */
export interface SceneColors {
  paper: string;
  ink: string;
  muted: string;
  faint: string;
  input: string;
  accent: string;
}

type RGB = Palette["edge"];

// Reads #rgb and #rrggbb, as getComputedStyle returns a custom property.
function toRGB(color: string): RGB {
  const hex = color.trim().slice(1);
  const full = hex.length === 3 ? [...hex].map((c) => c + c).join("") : hex;
  return [0, 2, 4].map((i) => parseInt(full.slice(i, i + 2), 16)) as RGB;
}

/**
 * An ascii-things palette in the page's own colours: greys from quiet to ink
 * on the page's paper, and the accent as the only hue.
 */
export function scenePalette(colors: SceneColors, dark: boolean): Palette {
  const { paper, ink, muted, faint, input, accent } = colors;
  return {
    name: "tk",
    dark,
    background: paper,
    // The same as the paper, so the scene's grid lines do not show.
    grid: paper,
    fish: [input, faint, muted, muted, ink],
    wake: toRGB(muted),
    heat: toRGB(accent),
    heatHot: toRGB(ink),
    accents: [accent, muted, ink],
    eye: accent,
    mark: toRGB(ink),
    textOnBody: paper,
    textOnBodyAlt: paper,
    edge: toRGB(muted),
  };
}
