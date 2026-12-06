import { useCallback, useSyncExternalStore } from 'react';

export const MOBILE_BREAKPOINT_PX = 768;

/**
 * Viewports at or below this width use the compact (card) layout on the
 * list pages (Inbounds, Clients) instead of the fixed-width desktop table.
 *
 * A phone in a browser's "desktop site" mode renders at a ~980px layout
 * viewport, so the 768px mobile breakpoint never fires there — yet the
 * desktop table (~1400px of fixed columns) cannot fit an ~860px content
 * window: its right columns hide behind a horizontal scroll with no cue,
 * the card header clips, and popovers anchored inside the scrolled table
 * escape the viewport. The card layout fills the width at any size, so
 * 1024px (desktop-mode phones + small tablets) is the cut; real desktops
 * (>=1280px) keep the table.
 */
export const COMPACT_LIST_BREAKPOINT_PX = 1024;

/**
 * Tracks whether the viewport is narrower than `breakpoint`.
 *
 * Uses the native `matchMedia` change event instead of the `resize` event so
 * that state updates fire only when the query actually flips, not on every
 * pixel change during a window drag.
 */
export function useMediaQuery(breakpoint: number = MOBILE_BREAKPOINT_PX) {
  const query = `(max-width: ${breakpoint}px)`;

  const subscribe = useCallback(
    (onStoreChange: () => void) => {
      const mql = window.matchMedia(query);
      mql.addEventListener('change', onStoreChange);
      return () => mql.removeEventListener('change', onStoreChange);
    },
    [query],
  );

  const isMobile = useSyncExternalStore(
    subscribe,
    () => window.matchMedia(query).matches,
    () => false,
  );

  return { isMobile };
}
