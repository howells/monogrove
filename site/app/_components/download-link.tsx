"use client";

import { posthog } from "posthog-js";

/** A link to a release's disk image that counts the click. */
export const DownloadLink = ({
  children,
  className,
  href,
  version,
}: {
  children: React.ReactNode;
  className: string;
  href: string;
  version: string;
}) => (
  <a
    href={href}
    className={className}
    onClick={() => {
      posthog.capture("download clicked", { version });
    }}
  >
    {children}
  </a>
);
