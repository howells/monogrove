import { SiteFooter } from "./site-footer";

/**
 * The `.d1` wrapper every page shares: the themed root, the page's one `main`
 * landmark and the footer. The tokens, type classes and motion rules are in
 * globals.css, and light or dark follows the reader's system setting.
 *
 * `main` is a growing flex column because the sections inside it use `flex-1`;
 * the 404 pins its headline to the bottom of a full-height section that way.
 * The footer stays outside `main`, where a `footer` still counts as the
 * contentinfo landmark.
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
