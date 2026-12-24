import type { Metadata } from "next";

import { DownloadLink } from "../_components/download-link";
import { SiteHeader } from "../_components/site-header";
import { SitePageShell } from "../_components/site-page-shell";
import { formatDownloadSize, readReleases } from "../_lib/appcast";
import { RELEASES_URL } from "../_lib/links";

/**
 * /changelog — the human-readable view of public/appcast.xml.
 *
 * The feed stays the sole source of release data: it is what the in-app
 * updater and Homebrew's livecheck read, so publishing a release updates
 * this page as a side effect and the two can't disagree. Parsing happens on
 * the server at build time (see ../_lib/appcast), and everything rendered
 * here is plain text — no dangerouslySetInnerHTML.
 */

const description =
  "Every Monogrove release, with what changed, the minimum macOS version and a direct download.";

export const metadata: Metadata = {
  alternates: {
    canonical: "/changelog",
  },
  description,
  openGraph: {
    description,
    title: "Changelog · Monogrove",
    type: "website",
    url: "/changelog",
  },
  title: "Changelog · Monogrove",
};

export default async function ChangelogPage() {
  const releases = await readReleases();

  return (
    <SitePageShell>
      <section className="flex-1 px-6 pt-8 pb-10 sm:px-10 sm:pt-12 sm:pb-14">
        <div className="mx-auto max-w-[1200px]">
          <SiteHeader />

          <h1
            className="display"
            style={{
              fontSize: "clamp(48px, 9vw, 132px)",
              letterSpacing: "-0.035em",
              lineHeight: 0.92,
              marginLeft: "-0.05em",
              textBoxEdge: "cap descent",
              textBoxTrim: "trim-both",
            }}
          >
            Changelog.
          </h1>

          <p className="lead mt-10 max-w-2xl text-pretty">
            Every release, newest first. Older versions stay available to
            download.
          </p>

          <ol className="mt-16">
            {releases.map((release) => (
              <li
                key={release.version}
                className="border-line-strong border-t border-dashed pt-6 pb-14 md:grid md:grid-cols-12 md:gap-x-8"
              >
                <div className="md:col-span-4 lg:col-span-3">
                  <h2 className="heading">{release.version}</h2>
                  <p className="prose mt-1">
                    <time dateTime={release.publishedAt}>
                      {release.publishedLabel}
                    </time>
                  </p>
                  <p className="prose">
                    Requires macOS {release.minimumSystemVersion} or later
                  </p>
                  <DownloadLink
                    href={release.downloadUrl}
                    version={release.version}
                    className="prose border-teal text-teal-deep mt-4 inline-flex min-h-11 items-center gap-3 rounded-md border px-4"
                  >
                    <span>Download {release.version}</span>
                    <span className="text-ink-faint">
                      {formatDownloadSize(release.downloadBytes)}
                    </span>
                  </DownloadLink>
                </div>

                <div className="mt-10 grid gap-8 md:col-span-8 md:mt-0 lg:col-span-9">
                  {release.sections.map((section) => (
                    <section key={section.heading}>
                      <h3 className="prose text-ink font-semibold">
                        {section.heading}
                      </h3>
                      <ul className="marker:text-ink-faint mt-3 grid max-w-[72ch] list-disc gap-3 pl-5">
                        {section.items.map((item) => (
                          <li key={item} className="prose text-pretty">
                            {item}
                          </li>
                        ))}
                      </ul>
                    </section>
                  ))}
                </div>
              </li>
            ))}
          </ol>

          <p className="prose">
            Checksums for each download are on{" "}
            <a
              href={RELEASES_URL}
              className="d1-link text-teal-deep underline underline-offset-4"
            >
              GitHub releases
            </a>
            .
          </p>
        </div>
      </section>
    </SitePageShell>
  );
}
