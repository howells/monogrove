import Link from "next/link";

import { SiteHeader } from "./_components/site-header";
import { SitePageShell } from "./_components/site-page-shell";

/** The 404 page: the homepage's hero treatment, with one way out. */
export default function NotFound() {
  return (
    <SitePageShell>
      <section className="flex-1 px-6 pt-8 pb-10 sm:px-10 sm:pt-12 sm:pb-14">
        <div className="mx-auto max-w-[1200px]">
          <SiteHeader />

          <h1
            className="display"
            style={{
              fontSize: "clamp(56px, 11vw, 168px)",
              letterSpacing: "-0.035em",
              lineHeight: 0.92,
              marginLeft: "-0.05em",
              textBoxEdge: "cap descent",
              textBoxTrim: "trim-both",
            }}
          >
            404.
          </h1>

          <p className="lead mt-10 max-w-2xl text-pretty">
            There’s no page at this address.
          </p>

          <Link
            href="/"
            className="prose border-teal text-teal-deep mt-8 inline-flex min-h-11 items-center rounded-md border px-4"
          >
            Go to the homepage
          </Link>
        </div>
      </section>
    </SitePageShell>
  );
}
