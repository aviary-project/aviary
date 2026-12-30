import styles from "./SessionInfo.module.css";

// How near something is to its limit, as a line.
export function Meter({
  label,
  used,
  limit,
}: {
  label: string;
  used: number;
  limit: number;
}) {
  const fraction = limit > 0 ? Math.min(1, Math.max(0, used / limit)) : 0;
  return (
    <div
      className={styles.meter}
      role="meter"
      aria-label={label}
      aria-valuenow={Math.round(fraction * 100)}
      aria-valuemin={0}
      aria-valuemax={100}
      data-high={fraction >= 0.85 || undefined}
    >
      <span style={{ width: fraction * 100 + "%" }} />
    </div>
  );
}
