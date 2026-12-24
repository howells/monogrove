import { SiteFooter } from "./site-footer";

/**
 * SitePageShell — the `.d1` page wrapper every route shares.
 *
 * The Daylight Console tokens, type classes and motion rules live in
 * globals.css; this component owns the markup half: the themed root, the
 * single `main` landmark and the site footer, so /changelog, /privacy and the
 * 404 are native to the homepage's visual system rather than approximations
 * of it.
 *
 * Light and dark follow the reader's system setting (see globals.css).
 *
 * Every route that uses this shell is a page, so the shell is the right place
 * to emit the single `main` landmark rather than repeating one per route.
 *
 * `main` is `flex flex-1 flex-col` rather than a plain block for two reasons:
 * it takes over the growth the page sections used to get as direct children of
 * the root, and it re-establishes the column flex context those sections' own
 * `flex-1` depends on (the 404 pins its headline with `margin-top: auto`
 * inside a full-height section). The footer stays a sibling — a `footer`
 * nested inside `main` stops mapping to the contentinfo landmark.
 */
export const SitePageShell = ({
  children,
  className = "",
}: {
  children: React.ReactNode;
  className?: string;
}) => (
  <div className={`d1 flex min-h-screen flex-col ${className}`}>
    <main className="flex flex-1 flex-col">{children}</main>
    <SiteFooter />
  </div>
);
