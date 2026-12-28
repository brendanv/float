import { useRef } from "react";
import { isTypingTarget } from "@/lib/shortcuts.js";

const START_PX = 10; // before this a touch may still be a tap or a scroll
const THRESHOLD_PX = 96;
const RESISTANCE = 0.25; // how far a card follows a swipe that does nothing

const reducedMotion = () => window.matchMedia("(prefers-reduced-motion: reduce)").matches;

// useSwipe makes an element follow a horizontal touch and calls onLeft or
// onRight once it is let go past the threshold. They return false when they
// did nothing, and the element springs back. canRight says up front whether a
// right swipe will do anything. Spread the result on the element: it leaves
// vertical scrolling to the browser, and data-swipe is "left" or "right" while
// letting go would count.
export function useSwipe({ onLeft, onRight, canRight }) {
  const touch = useRef(null);
  const swipedAt = useRef(-Infinity);

  function release(el, animate) {
    touch.current = null;
    delete el.dataset.swipe;
    el.style.transition = animate && !reducedMotion() ? "transform 150ms ease-out" : "";
    el.style.transform = "";
  }

  return {
    style: { touchAction: "pan-y" },

    onPointerDown(e) {
      if (e.pointerType !== "touch" || !e.isPrimary) return;
      // Events from a portal (the account list) bubble here through React.
      if (!e.currentTarget.contains(e.target) || isTypingTarget(e.target)) return;
      touch.current = { id: e.pointerId, x: e.clientX, y: e.clientY, active: false };
    },

    onPointerMove(e) {
      const t = touch.current;
      if (t?.id !== e.pointerId) return;
      const dx = e.clientX - t.x;
      const dy = e.clientY - t.y;
      if (!t.active) {
        if (Math.abs(dy) > START_PX && Math.abs(dy) >= Math.abs(dx)) touch.current = null;
        if (Math.abs(dx) <= START_PX || Math.abs(dy) >= Math.abs(dx)) return;
        t.active = true;
        e.currentTarget.setPointerCapture(e.pointerId);
        e.currentTarget.style.transition = "";
      }
      const allowed = dx < 0 || canRight;
      e.currentTarget.style.transform = `translateX(${allowed ? dx : dx * RESISTANCE}px)`;
      if (allowed && Math.abs(dx) >= THRESHOLD_PX) e.currentTarget.dataset.swipe = dx < 0 ? "left" : "right";
      else delete e.currentTarget.dataset.swipe;
    },

    onPointerUp(e) {
      const t = touch.current;
      if (t?.id !== e.pointerId) return;
      const dx = e.clientX - t.x;
      if (!t.active) {
        touch.current = null;
        return;
      }
      swipedAt.current = e.timeStamp;
      const past = Math.abs(dx) >= THRESHOLD_PX;
      const acted = past && (dx < 0 ? onLeft() : canRight && onRight());
      release(e.currentTarget, !acted);
    },

    // The browser took the touch over to scroll.
    onPointerCancel(e) {
      if (touch.current?.id === e.pointerId) release(e.currentTarget, true);
    },

    // A swipe that ends on a button must not also press it. The click, if the
    // browser sends one, follows at once.
    onClickCapture(e) {
      if (e.timeStamp - swipedAt.current > 50) return;
      e.preventDefault();
      e.stopPropagation();
    },
  };
}
