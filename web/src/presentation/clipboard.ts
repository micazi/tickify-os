// navigator.clipboard only exists in secure contexts (https or localhost). A dashboard opened over
// the LAN (http://192.168.x.x) falls back to a selected textarea and execCommand("copy").
export async function writeClipboard(text: string): Promise<void> {
  if (window.isSecureContext && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text);
      return;
    } catch {
      // Permission or focus issues: try the fallback below.
    }
  }
  const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  // Inside an open dialog, the focus trap would pull focus away from a textarea on <body>.
  const host = previous?.closest<HTMLElement>("[role=dialog], [role=alertdialog]") ?? document.body;
  const area = document.createElement("textarea");
  area.value = text;
  area.setAttribute("readonly", "");
  area.setAttribute("aria-hidden", "true");
  area.style.cssText = "position:fixed;top:0;left:0;width:1px;height:1px;opacity:0;pointer-events:none;";
  host.append(area);
  try {
    area.focus({ preventScroll: true });
    area.select();
    area.setSelectionRange(0, text.length);
    if (!document.execCommand("copy")) throw new Error("copy command was rejected");
  } finally {
    area.remove();
    previous?.focus({ preventScroll: true });
  }
}
