import { useId } from "react";
import styles from "./Ring.module.css";

// A key or a token, as the ring that tells one bird from another: a band of metal with
// how it begins engraved in it, or a small one in a few flat tones, without a text.
export function Ring({ text, size = 26 }: { text?: string; size?: number }) {
  const id = useId();
  if (text === undefined) {
    return (
      <svg
        className={styles.small}
        width={size}
        height={size * 0.8}
        viewBox="0 0 40 32"
        aria-hidden
      >
        <path d="M3 9V22.5C3 26.6 10.6 30 20 30S37 26.6 37 22.5V9Z" />
        <path d="M3 9V22.5C3 24.9 5.6 27 9.6 28.4V14.5Z" />
        <path d="M37 9V22.5C37 24.9 34.4 27 30.4 28.4V14.5Z" />
        <ellipse cx="20" cy="9" rx="17" ry="7" />
        <path d="M13 22.6C17.5 23.6 22.5 23.6 27 22.6" />
      </svg>
    );
  }
  return (
    <svg
      className={styles.large}
      width={size}
      height={size * 0.78}
      viewBox="0 0 200 156"
      aria-hidden
    >
      <defs>
        <linearGradient id={`${id}band`}>
          <stop offset="0" stopColor="#7f868f" />
          <stop offset="0.14" stopColor="#c9ced4" />
          <stop offset="0.32" stopColor="#f5f6f8" />
          <stop offset="0.55" stopColor="#c3c8cf" />
          <stop offset="0.8" stopColor="#e6e9ec" />
          <stop offset="1" stopColor="#767d86" />
        </linearGradient>
        <linearGradient id={`${id}inside`}>
          <stop offset="0" stopColor="#30353c" />
          <stop offset="0.5" stopColor="#6b727b" />
          <stop offset="1" stopColor="#30353c" />
        </linearGradient>
        <path id={`${id}line`} d="M22 92C52 113 148 113 178 92" />
      </defs>
      <ellipse cx="100" cy="42" rx="90" ry="30" fill={`url(#${id}inside)`} />
      <path
        d="M10 42C10 58.6 50 72 100 72S190 58.6 190 42V108C190 126 150 140 100 140S10 126 10 108Z"
        fill={`url(#${id}band)`}
      />
      <path
        className={styles.rim}
        d="M10 42C10 58.6 50 72 100 72S190 58.6 190 42"
      />
      <text>
        <textPath href={`#${id}line`} startOffset="50%">
          {text}
        </textPath>
      </text>
    </svg>
  );
}
