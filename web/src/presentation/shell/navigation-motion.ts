const entrances = new WeakMap<HTMLElement, Animation>();

export function animateNavigation(element: HTMLElement | undefined): void {
  if (!element) return;
  entrances.get(element)?.cancel();
  entrances.delete(element);
  if (window.matchMedia("(prefers-reduced-motion: reduce)").matches || typeof element.animate !== "function") return;

  // Animate existing containers so navigation doesn't remount forms or live data.
  const animation = element.animate([
    { opacity: 0, transform: "translateY(12px)" },
    { opacity: 1, transform: "translateY(0)" },
  ], { duration: 400, easing: "cubic-bezier(.4, 0, .2, 1)" });
  entrances.set(element, animation);
}
