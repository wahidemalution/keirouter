import { useEffect, useRef, useState } from "react";
import type { Palette } from "ascii-things";
import { useReducedMotion } from "../../lib/tk/reducedMotion";
import { scenePalette } from "../../lib/tk/scenePalette";

interface Scene {
  resize(): void;
  setOptions(options: { palette: Palette }): void;
  pause(): void;
  resume(): void;
  destroy(): void;
}

interface SceneSetup {
  palette: Palette;
  fontFamily: string;
}

/** Loads a scene's code and returns the function that starts it on a canvas. */
export type SceneLoader = () => Promise<(canvas: HTMLCanvasElement, setup: SceneSetup) => Scene>;

const WARM_UP_MS = 1000;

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
export function SceneArt({ load, paused = false }: { load: SceneLoader; paused?: boolean }) {
  const reduced = useReducedMotion();
  const [scene, setScene] = useState<Scene | null>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const warm = useRef<Scene | null>(null);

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
    if (!scene) return;
    if (!paused) {
      warm.current = scene;
      scene.resume();
      return;
    }
    // A scene that is paused before it ever ran stays empty, so a new one gets
    // a moment to draw itself first.
    const timer = window.setTimeout(() => scene.pause(), warm.current === scene ? 0 : WARM_UP_MS);
    return () => window.clearTimeout(timer);
  }, [scene, paused]);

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
