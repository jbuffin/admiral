/** Selects an element's text, for a person to copy when the clipboard refuses. */
export function selectText(el: Node) {
  const range = document.createRange();
  range.selectNodeContents(el);
  getSelection()?.removeAllRanges();
  getSelection()?.addRange(range);
}
