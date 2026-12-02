import type { CSSProperties, MouseEvent, ReactNode } from "react";
import { currentProject } from "../api";
import { toPath } from "../routes";
import { useApp } from "../store";

/** A row or item that opens a page. It's a real link, so it can be copied or
 * opened in a new tab; a plain click opens the page in this tab without
 * reloading the app. */
export function PageLink({ to, className, style, children }: { to: string; className?: string; style?: CSSProperties; children: ReactNode }) {
  const select = useApp((s) => s.select);
  const active = useApp((s) => s.selected === to);
  const onClick = (e: MouseEvent<HTMLAnchorElement>) => {
    // New tab, new window, download: the browser's job.
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    select(to);
  };
  return (
    <a href={toPath(to, currentProject()) ?? undefined} className={className} style={style} aria-current={active ? "page" : undefined} onClick={onClick}>
      {children}
    </a>
  );
}
