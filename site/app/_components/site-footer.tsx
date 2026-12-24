import Link from "next/link";

import { SOURCE_URL } from "../_lib/links";

/**
 * The footer on every page, rendered by SitePageShell. The `nav` is named
 * because a page may have more than one navigation landmark.
 */

const footerLinkClass = "d1-link inline-flex min-h-11 items-center";
const footerLinkStyle = { color: "var(--teal-deep)" };

// Read once when the module loads, so a static page shows the year it was built.
const currentYear = new Date().getFullYear();

export const SiteFooter = () => (
  <footer className="border-t border-[var(--line)] px-6 py-8 sm:px-10">
    <nav
      aria-label="Site"
      className="prose mx-auto flex max-w-[1200px] flex-wrap items-center justify-between gap-x-6"
    >
      <p>© {currentYear} Howells. Requires macOS 26 or later.</p>
      <div className="flex flex-wrap items-center gap-x-5">
        <Link
          href="/changelog"
          className={footerLinkClass}
          style={footerLinkStyle}
        >
          Changelog
        </Link>
        <Link
          href="/privacy"
          className={footerLinkClass}
          style={footerLinkStyle}
        >
          Privacy
        </Link>
        <a
          href={SOURCE_URL}
          className={footerLinkClass}
          style={footerLinkStyle}
        >
          GitHub
        </a>
      </div>
    </nav>
  </footer>
);
