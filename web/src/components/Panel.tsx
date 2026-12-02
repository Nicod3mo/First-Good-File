import type { ReactNode } from "react";

interface PanelProps {
  id: string;
  step: string;
  title: string;
  description?: ReactNode;
  badge?: ReactNode;
  children: ReactNode;
}

/** A numbered sidebar card. */
export function Panel({ id, step, title, description, badge, children }: PanelProps) {
  const titleId = `${id}-title`;
  return (
    <section className="panel" id={id} aria-labelledby={titleId}>
      <header className="panel-header">
        <span className="panel-step" aria-hidden="true">
          {step}
        </span>
        <div className="panel-heading">
          <h2 id={titleId}>
            {title}
            {badge}
          </h2>
          {description ? <p>{description}</p> : null}
        </div>
      </header>
      <div className="panel-body">{children}</div>
    </section>
  );
}

interface CalloutProps {
  id?: string;
  tone?: "error" | "info";
  title: ReactNode;
  children?: ReactNode;
}

export function Callout({ id, tone = "error", title, children }: CalloutProps) {
  return (
    <div id={id} className={`callout callout-${tone}`} role={tone === "error" ? "alert" : "status"}>
      <p className="callout-title">{title}</p>
      {children}
    </div>
  );
}
