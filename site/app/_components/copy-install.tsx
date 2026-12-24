"use client";

import { posthog } from "posthog-js";
import { useEffect, useRef, useState } from "react";

/** Homebrew only installs from a third-party tap that is added and trusted. */
const STEPS = [
  "brew tap howells/tap",
  "brew trust howells/tap",
  "brew install --cask monogrove",
];

type CopyStatus = "copied" | "failed" | "idle";

const STATUS_MESSAGES: Record<CopyStatus, string> = {
  copied: "Install commands copied to your clipboard.",
  failed:
    "Couldn't reach the clipboard. Select the commands above and copy them.",
  idle: "",
};

const BUTTON_LABELS: Record<CopyStatus, string> = {
  copied: "Copied",
  failed: "Copy failed",
  idle: "Copy commands",
};

/**
 * CopyInstall — the Homebrew commands and a button that copies them as one
 * line. A polite status region announces the copy, or how to do it by hand.
 */
export const CopyInstall = () => {
  const [status, setStatus] = useState<CopyStatus>("idle");
  const resetTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(
    () => () => {
      if (resetTimerRef.current !== null) {
        clearTimeout(resetTimerRef.current);
      }
    },
    []
  );

  const copyCommand = async () => {
    if (resetTimerRef.current !== null) {
      clearTimeout(resetTimerRef.current);
      resetTimerRef.current = null;
    }

    try {
      await navigator.clipboard.writeText(STEPS.join(" && "));
      setStatus("copied");
      posthog.capture("install commands copied");
      resetTimerRef.current = setTimeout(() => {
        setStatus("idle");
        resetTimerRef.current = null;
      }, 1600);
    } catch {
      setStatus("failed");
    }
  };

  return (
    <div>
      <pre className="mono text-ink mt-5 whitespace-pre-wrap">
        {STEPS.join("\n")}
      </pre>
      <button
        type="button"
        onClick={() => {
          void copyCommand();
        }}
        className="prose d1-link text-teal-deep mt-3 inline-flex min-h-11 cursor-pointer items-center underline underline-offset-4"
      >
        {BUTTON_LABELS[status]}
      </button>
      <output aria-live="polite" className="sr-only">
        {STATUS_MESSAGES[status]}
      </output>
    </div>
  );
};
