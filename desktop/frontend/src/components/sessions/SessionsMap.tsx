import { useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { PhaseMark } from "./PhaseMark";
import { folderTitle } from "./SessionsFolders";
import { layoutTopics, TOPIC_PAGE, type Topic } from "./session-map";
import type { SessionRowView } from "./session-row-view";
import { sessionViewCopy } from "./session-view-copy";
import type { SessionsFolder } from "./sessions-model";
import { menuTriggers } from "./useSessionMenu";
import "./session-map.css";

type Props = {
  rows: SessionRowView[];
  folder: SessionsFolder;
  locale: Locale;
  labels: AppCopy;
  menuId: string;
  onOpen: (row: SessionRowView) => void;
  onMenu: (row: SessionRowView, at: { x: number; y: number }) => void;
};

/** Horizontal movement follows an edge, vertical movement stays on the same level of the map. */
function neighbor(nodes: Topic[], current: Topic, key: string) {
  const vertical = key === "ArrowDown" || key === "ArrowUp";
  const sign = key === "ArrowDown" || key === "ArrowRight" ? 1 : -1;
  const level = current.x - current.side * current.width / 2;
  let best: Topic | undefined;
  for (const node of nodes) {
    if (vertical) {
      // The Show More node is narrower but still sits on its siblings' level.
      if (node.side !== current.side || node.x - node.side * node.width / 2 !== level || (node.y - current.y) * sign <= 0) continue;
    } else if (sign === current.side) {
      if (node.parent !== current) continue;
    } else {
      if (current.parent) return current.parent;
      if (node.parent || node.side === current.side) continue;
    }
    if (!best || Math.abs(node.y - current.y) < Math.abs(best.y - current.y)) best = node;
  }
  return best;
}

export function SessionsMap({ rows, folder, locale, labels, menuId, onOpen, onMenu }: Props) {
  const copy = sessionViewCopy[locale];
  const hint = useId();
  const pan = useRef<{ id: number; x: number; y: number } | null>(null);
  const viewport = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ width: 0, height: 0 });
  const [limits, setLimits] = useState(new Map<string, number>());
  const [zoom, setZoom] = useState<number | "auto" | "fit">("auto");
  const twoSides = size.width >= 880;
  const { nodes, width, height, root } = useMemo(
    () => layoutTopics(rows, folder === "all", limits, twoSides), [rows, folder, limits, twoSides],
  );
  const fit = size.width && size.height ? Math.min(1, size.width / width, size.height / height) : 1;
  // Do not reduce a busy project to unreadable specks on first entry. Fit is always available.
  const scale = zoom === "auto" ? Math.max(.8, fit) : zoom === "fit" ? fit : zoom;
  const reveal = useRef<{ parentKey: string; index: number } | null>(null);
  const center = useRef<{ x: number; y: number } | null>(null);
  const buttons = useRef(new Map<string, HTMLButtonElement>());

  useLayoutEffect(() => {
    const box = viewport.current!;
    const measure = () => setSize({ width: box.clientWidth, height: box.clientHeight });
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(box);
    return () => observer.disconnect();
  }, []);

  useLayoutEffect(() => {
    const box = viewport.current!;
    const anchor = center.current;
    center.current = null;
    box.scrollLeft = (box.scrollWidth - box.clientWidth) / 2 + (anchor?.x ?? 0) * scale;
    box.scrollTop = (box.scrollHeight - box.clientHeight) / 2 + (anchor?.y ?? 0) * scale;
    if (box.contains(document.activeElement)) document.activeElement?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
  }, [width, height, scale, size.width, size.height]);

  useLayoutEffect(() => {
    const pending = reveal.current;
    if (!pending) return;
    reveal.current = null;
    const topic = nodes.filter((node) => node.parent?.key === pending.parentKey)[pending.index];
    buttons.current.get(topic?.key ?? pending.parentKey)?.focus();
  }, [nodes]);

  const changeZoom = (value: number | "fit") => {
    const box = viewport.current!;
    // Zoom around the user's current reading position, not the middle of the whole document.
    center.current = value === "fit" || value === scale ? null : {
      x: (box.scrollLeft - (box.scrollWidth - box.clientWidth) / 2) / scale,
      y: (box.scrollTop - (box.scrollHeight - box.clientHeight) / 2) / scale,
    };
    setZoom(value);
  };
  const zoomIn = () => changeZoom(Math.min(2, scale * 1.25));
  const zoomOut = () => { if (scale > .25) changeZoom(Math.max(.25, scale / 1.25)); };
  const setLimit = (key: string, value: number) => {
    const next = new Map(limits);
    // No disclosure history for sessions that have since left the bounded result set.
    if (next.size > rows.length) {
      const present = new Set(rows.map((row) => `session:${row.id}`));
      for (const old of next.keys()) if (old.startsWith("session:") && !present.has(old)) next.delete(old);
    }
    next.set(key, value);
    setLimits(next);
  };
  const toggle = (node: Topic) => setLimit(node.key, limits.get(node.key) === 0 ? TOPIC_PAGE : 0);
  const showMore = (parent: Topic) => {
    const index = limits.get(parent.key) ?? TOPIC_PAGE;
    reveal.current = { parentKey: parent.key, index };
    setLimit(parent.key, index + TOPIC_PAGE);
  };
  const onKey = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.defaultPrevented || event.metaKey || event.altKey || event.ctrlKey) return;
    const key = event.key;
    if (!["ArrowLeft", "ArrowRight", "ArrowDown", "ArrowUp", "Home", "End", "+", "=", "-", "0"].includes(key)) return;
    event.preventDefault();
    if (key === "+" || key === "=") return zoomIn();
    if (key === "-") return zoomOut();
    if (key === "0") return changeZoom("fit");
    const subject = (event.target as HTMLElement).closest<HTMLElement>("[data-topic]")?.dataset.topic;
    const current = nodes.find((node) => node.key === subject);
    if (!current) return;
    const next = key === "Home" ? nodes[0] : key === "End" ? nodes[nodes.length - 1] : neighbor(nodes, current, key);
    if (next) buttons.current.get(next.key)?.focus();
    else if (current.count && limits.get(current.key) === 0 && key === (current.side === 1 ? "ArrowRight" : "ArrowLeft")) toggle(current);
  };

  return (
    <div className="sessions-map" role="group" aria-label={copy.map} aria-describedby={hint}>
      <div ref={viewport} className="sessions-map-viewport" onKeyDown={onKey}
        onPointerDown={(event) => {
          if (event.button !== 0 || !event.isPrimary || event.pointerType === "touch" || (event.target as HTMLElement).closest("button")) return;
          const box = event.currentTarget;
          box.setPointerCapture(event.pointerId);
          pan.current = { id: event.pointerId, x: event.clientX + box.scrollLeft, y: event.clientY + box.scrollTop };
        }}
        onPointerMove={(event) => {
          if (pan.current?.id !== event.pointerId) return;
          event.currentTarget.scrollLeft = pan.current.x - event.clientX;
          event.currentTarget.scrollTop = pan.current.y - event.clientY;
        }}
        onLostPointerCapture={() => { pan.current = null; }}
      >
        <div className="sessions-map-frame" style={{ width: width * scale, height: height * scale }}>
          <div className="sessions-map-plane" style={{ width, height, transform: `translate(-50%, -50%) scale(${scale})` }}>
            <svg width={width} height={height} aria-hidden="true">
              {nodes.map((node) => <path key={node.key} data-folder={node.folder} d={node.path} strokeWidth={node.parent ? 1.5 : 2.5} />)}
            </svg>
            <div className="sessions-map-root" style={{ width: root.width, left: root.x, top: root.y }}>
              <Icon name="graph" />{folder === "archived" ? labels.archivedThreads : labels.allSessions}
            </div>
            {nodes.map((node) => {
              const { row, parent, more, key } = node;
              const expanded = limits.get(key) !== 0;
              const description = row ? [row.title, row.status, row.parent].filter(Boolean).join(" · ") : undefined;
              const bind = (button: HTMLButtonElement | null) => {
                if (button) buttons.current.set(key, button);
                else buttons.current.delete(key);
              };
              return (
                <div key={key} className="sessions-map-node" data-topic={key} data-folder={node.folder} data-side={node.side}
                  style={{ width: node.width, left: node.x, top: node.y }}>
                  {row ? (
                    <>
                      <button type="button" ref={bind} className={`sessions-map-session ${menuId === row.id ? "is-menu-open" : ""}`}
                        title={description} aria-label={description} aria-keyshortcuts="Shift+F10"
                        onClick={() => onOpen(row)} {...menuTriggers((at) => onMenu(row, at))}>
                        <span className="sessions-map-title">{row.title}</span>
                        <span className="sessions-map-status"><PhaseMark phase={row.phase} size={12} />
                          <span className={`sessions-status ${row.hint}`}>{row.status}</span>
                        </span>
                      </button>
                      {node.count > 0 && (
                        <button type="button" className="sessions-map-children" aria-expanded={expanded}
                          aria-label={copy.children(row.title, node.count)} title={copy.children(row.title, node.count)} onClick={() => toggle(node)}>
                          <Icon name={expanded ? "minus" : "plus"} size={12} />{node.count}
                        </button>
                      )}
                    </>
                  ) : more && parent ? (
                    <button className="sessions-map-more" type="button" ref={bind} onClick={() => showMore(parent)}>{labels.sessionsShowMore(more)}</button>
                  ) : (
                    <button className="sessions-map-phase" type="button" ref={bind} aria-expanded={expanded} onClick={() => toggle(node)}>
                      <span className="sessions-dot" aria-hidden="true" />{folderTitle(node.folder, labels)}
                      <span className="sessions-map-count">{node.count}</span><Icon name={expanded ? "minus" : "plus"} size={13} />
                    </button>
                  )}
                </div>
              );
            })}
          </div>
        </div>
      </div>
      <div className="sessions-map-tools">
        <span id={hint} title={copy.hint}>{copy.hint}</span>
        <IconButton icon={<Icon name="minus" size={14} />} label={copy.zoomOut} disabled={scale <= .25} onClick={zoomOut} />
        <Button size="sm" variant="ghost" aria-label={copy.actualSize} title={copy.actualSize} onClick={() => changeZoom(1)}>{Math.round(scale * 100)}%</Button>
        <IconButton icon={<Icon name="plus" size={14} />} label={copy.zoomIn} disabled={scale >= 2} onClick={zoomIn} />
        <Button size="sm" variant="ghost" onClick={() => changeZoom("fit")}>{copy.fit}</Button>
      </div>
    </div>
  );
}
