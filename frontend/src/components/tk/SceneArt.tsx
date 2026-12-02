import { useEffect, useRef, useState } from "react";
import type { Palette } from "ascii-things";
import { useReducedMotion } from "../../lib/tk/reducedMotion";
import { scenePalette } from "../../lib/tk/scenePalette";

interface Scene {
  resize(): void;
  setOptions(options: { palette: Palette }): void;
  destroy(): void;
}

interface SceneSetup {
  palette: Palette;
  fontFamily: string;
}

/** Loads a scene's code and returns the function that starts it on a canvas. */
export type SceneLoader = () => Promise<(canvas: HTMLCanvasElement, setup: SceneSetup) => Scene>;

function readPalette(canvas: HTMLCanvasElement): Palette {
  const style = getComputedStyle(canvas);
  const color = (name: string) => style.getPropertyValue(`--tk-${name}`);
  return scenePalette(
    {
      paper: color("paper"),
      ink: color("ink"),
      muted: color("muted"),
      faint: color("faint"),
      input: color("input"),
      accent: color("accent"),
    },
    canvas.closest("[data-theme]")?.getAttribute("data-theme") === "dark",
  );
}

/**
 * A decorative ascii-things scene filling its positioned parent. The scene
 * itself stops off screen, in a hidden tab and under reduced motion. Pass a
 * `load` defined outside the component: a new function restarts the scene.
 */
export function SceneArt({ load }: { load: SceneLoader }) {
  const reduced = useReducedMotion();
  const [scene, setScene] = useState<Scene | null>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);

  useEffect(() => {
    let started: Scene | null = null;
    let live = true;
    load().then(
      (start) => {
        const canvas = canvasRef.current;
        if (!live || !canvas) return;
        started = start(canvas, {
          palette: readPalette(canvas),
          fontFamily: getComputedStyle(canvas).fontFamily,
        });
        // The library makes it a Tab stop, but decoration has nothing to read.
        canvas.removeAttribute("tabindex");
        canvas.removeAttribute("aria-keyshortcuts");
        setScene(started);
      },
      () => {
        // The art is decoration: without its code the band stays plain.
      },
    );
    return () => {
      live = false;
      started?.destroy();
      setScene(null);
    };
  }, [load]);

  useEffect(() => {
    const canvas = canvasRef.current;
    const root = canvas?.closest("[data-theme]");
    if (!scene || !canvas || !root) return;
    const themes = new MutationObserver(() => {
      scene.setOptions({ palette: readPalette(canvas) });
      // Under reduced motion nothing repaints on its own.
      if (reduced) scene.resize();
    });
    themes.observe(root, { attributeFilter: ["data-theme"] });
    return () => themes.disconnect();
  }, [scene, reduced]);

  return <canvas ref={canvasRef} aria-hidden="true" className="tk-scene-canvas" />;
}
