import { Button, Result } from "antd";
import { useApp } from "../store";

/** Shown when an address names something that doesn't exist (a deleted load
 * test, a mistyped link), with a way back. */
export function NotFound({ title, back }: { title: string; back: { label: string; to: string | null } }) {
  const select = useApp((s) => s.select);
  return (
    <div className="page">
      <Result
        status="404"
        title={title}
        subTitle="It may have been renamed or deleted, or the link may be wrong."
        extra={<Button onClick={() => select(back.to)}>{back.label}</Button>}
      />
    </div>
  );
}
