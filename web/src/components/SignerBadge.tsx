import { Tag } from "antd";
import { signerLabel, type Provenance } from "../api";
import { ShieldCheck } from "../icons";

/** Who vouched for a plugin: "Approved by Pyro", "Signed by <source>" or "Unsigned",
 * with the signed author beside it. Only signed facts go here; index metadata such as
 * a repository link belongs elsewhere. */
export function SignerBadge({ provenance }: { provenance?: Provenance }) {
  const label = signerLabel(provenance);
  const verified = !!provenance?.verified;
  const official = verified && provenance?.signer === "Pyro";
  return (
    <span className="signer-badge">
      {verified ? (
        <Tag className={official ? "tag-accent" : undefined} icon={<ShieldCheck size={12} />}>
          {label}
        </Tag>
      ) : (
        <Tag color="warning">{label}</Tag>
      )}
      {verified && provenance?.author && <span className="muted small">by {provenance.author}</span>}
    </span>
  );
}
