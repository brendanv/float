// Shared checks for single-key shortcuts (the shell's N and ⌘K, the review
// page's keys).

// isTypingTarget is true when a keystroke belongs to a field, not a shortcut.
export function isTypingTarget(el) {
  if (!el) return false;
  if (el.isContentEditable) return true;
  return ["INPUT", "TEXTAREA", "SELECT"].includes(el.tagName);
}

// One that is animating out no longer counts.
const OPEN_OVERLAY = ["dialog", "alertdialog", "menu", "listbox"]
  .map((role) => `[role="${role}"]:not([data-closed], [data-state="closed"])`)
  .join(", ");

// overlayOpen is true while a dialog, sheet, popover, menu or option list is
// open (the command palette counts).
export function overlayOpen() {
  return !!document.querySelector(OPEN_OVERLAY);
}
