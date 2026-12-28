// Copy text to the clipboard. The async Clipboard API only exists in secure
// contexts (HTTPS or localhost), so panels served over plain HTTP on an IP
// address fall back to a hidden textarea + document.execCommand("copy").
export async function copyText(text: string): Promise<boolean> {
  if (typeof navigator !== "undefined" && navigator.clipboard && (typeof window === "undefined" || window.isSecureContext)) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // Permission denied or document not focused — try the legacy path.
    }
  }
  if (typeof document === "undefined") return false;
  try {
    const textarea = document.createElement("textarea");
    textarea.value = text;
    textarea.setAttribute("readonly", "");
    textarea.style.position = "fixed";
    textarea.style.top = "0";
    textarea.style.left = "-9999px";
    textarea.style.opacity = "0";
    document.body.appendChild(textarea);
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    textarea.focus();
    textarea.select();
    textarea.setSelectionRange(0, textarea.value.length);
    const ok = document.execCommand("copy");
    document.body.removeChild(textarea);
    previous?.focus?.();
    return ok;
  } catch {
    return false;
  }
}
