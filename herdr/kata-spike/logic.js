// Pure decisions over the TSP node tree, kept apart from GPUI so they also run under Bun against a tree serve sent.

/**
 * The action event a drag release sends, or null for none. drag names the dragged node (id) and its drag container (list);
 * over names the node under the pointer (id) and whether the pointer was on its lower half (after). Within the container the
 * release reorders: act is the container's drag, value the new 0-based index. Elsewhere it lands on the innermost node with
 * drop, from the target up: act is that drop, value "before" or "after" (tern-sdk ui.Common Drag and Drop).
 */
export function dropEvent(findNode, drag, over) {
  if (!drag || !over || over.id === drag.id) return null;
  const list = findNode(drag.list);
  const target = findNode(over.id);
  if (!list || !target) return null;
  if (target.parent?.id === list.id && list.p.drag) {
    const ids = list.c.map((c) => c.id);
    const from = ids.indexOf(drag.id);
    let to = ids.indexOf(target.id) + (over.after ? 1 : 0);
    if (to > from) to--;
    if (from < 0 || to === from) return null;
    return { ev: "action", id: list.id, act: list.p.drag, item: drag.id, value: to };
  }
  for (let n = target; n; n = n.parent) {
    if (n.p.drop) return { ev: "action", id: n.id, act: n.p.drop, item: drag.id, value: over.after ? "after" : "before" };
  }
  return null;
}
