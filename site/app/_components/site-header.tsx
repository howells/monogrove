import Image from "next/image";
import Link from "next/link";

import { SOURCE_URL } from "../_lib/links";

/** SiteHeader — the row above the headline on every page. */
export const SiteHeader = () => (
  <header className="mb-10 flex w-full items-center justify-between gap-4">
    <Link
      href="/"
      aria-label="Monogrove home"
      className="prose d1-link text-ink inline-flex min-h-11 items-center gap-2.5 font-semibold"
    >
      <Image src="/icon.png" alt="" width={36} height={36} preload />
      <span>Monogrove</span>
    </Link>
    <nav aria-label="Header" className="prose flex items-center gap-5">
      <Link
        href="/changelog"
        className="d1-link hover:text-ink inline-flex min-h-11 items-center"
      >
        Changelog
      </Link>
      <a
        href={SOURCE_URL}
        className="d1-link hover:text-ink inline-flex min-h-11 items-center"
      >
        GitHub
      </a>
    </nav>
  </header>
);
