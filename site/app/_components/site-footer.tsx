import Link from "next/link";

import { SOURCE_URL } from "../_lib/links";

/**
 * SiteFooter — the shared footer row, rendered by SitePageShell on every route.
 *
 * The `footer` element only maps to the contentinfo landmark while it is a
 * top-level region, so SitePageShell keeps it a sibling of `main` rather than
 * nesting it inside. The inner `nav` carries an explicit name because a page
 * may hold more than one navigation landmark.
 *
 * Internal routes use next/link for client-side navigation; the GitHub
 * link is external, so it stays a plain anchor.
 */

const footerLinkClass = "d1-link inline-flex min-h-11 items-center";
const footerLinkStyle = { color: "var(--teal-deep)" };

// Rendered server-side; hoisted out of JSX so the timestamp is read at
// render time rather than reached from the tree.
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
