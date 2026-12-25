// The public pages' hero scenes, one per page, from ascii-things. Each loads
// only with its page. Sharks, robots, jellyfish and the dog are the library's
// scenes that can be drawn in both of the page's themes.

import { HERO_EVENTS, type HeroEvent } from "../../lib/tk/heroEvents";
import type { SceneLoader } from "./SceneArt";

const isPhone = (canvas: HTMLCanvasElement) => canvas.clientWidth < 640;

export const sharks: SceneLoader = async () => {
  const { createSharks } = await import("ascii-things/sharks");
  return (canvas, setup) => createSharks(canvas, { ...setup, seed: 7, calm: true });
};

export const robots: SceneLoader = async () => {
  const { createRobots } = await import("ascii-things/robots");
  // These seeds start with the fewest robots behind the letters.
  return (canvas, setup) =>
    createRobots(canvas, { ...setup, ...(isPhone(canvas) ? { seed: 9, count: 4 } : { seed: 2, count: 8 }), calm: true });
};

export const jellyfish: SceneLoader = async () => {
  const { createJellyfish } = await import("ascii-things/jellyfish");
  return (canvas, setup) =>
    createJellyfish(canvas, { ...setup, seed: 3, count: isPhone(canvas) ? 4 : 8, calm: true });
};

export const dogs: SceneLoader = async () => {
  const { createDog } = await import("ascii-things/dog");
  return (canvas, setup) =>
    createDog(canvas, { ...setup, seed: 7, count: isPhone(canvas) ? 1 : 2, calm: true });
};

/** Always drawn on black: use it with PageHero's `onBlack`. */
export const starlings: SceneLoader = async () => {
  const { createStarlings } = await import("ascii-things/starlings");
  return (canvas, setup) => {
    const scene = createStarlings(canvas, {
      ...setup,
      palette: "mono",
      seed: 11,
      count: isPhone(canvas) ? 90 : 220,
      calm: true,
    });
    return {
      resize: () => scene.resize(),
      // CSS gives it the theme's colours, so its own stay as they are.
      setOptions: () => {},
      pause: () => scene.pause(),
      resume: () => scene.resume(),
      destroy: () => scene.destroy(),
    };
  };
};

const eventScene = (event: HeroEvent): SceneLoader => async () => {
  const [{ createEventScene }, { EVENT_ART }] = await Promise.all([import("./events/stage"), import("./events/art")]);
  return (canvas, setup) => createEventScene(EVENT_ART[event], canvas, setup);
};

/** The scene PageHero shows on every page while an event is on. */
export const eventScenes = Object.fromEntries(HERO_EVENTS.map(({ id }) => [id, eventScene(id)])) as Record<HeroEvent, SceneLoader>;
