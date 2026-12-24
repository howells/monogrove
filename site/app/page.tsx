/**
 * Monogrove homepage. The headline says what the app does, and each section
 * that makes a claim shows the part of the app that backs it up.
 */

/* oxlint-disable react-doctor/nextjs-missing-metadata -- metadata is centralized in the root layout and inherited by this page */

import Image from "next/image";

import { AppPicture } from "./_components/app-picture";
import { CopyInstall } from "./_components/copy-install";
import { DownloadLink } from "./_components/download-link";
import { SiteHeader } from "./_components/site-header";
import { SitePageShell } from "./_components/site-page-shell";
import type { Release } from "./_lib/appcast";
import { readLatestRelease } from "./_lib/appcast";

const WINDOW_SHADOW =
  "[filter:drop-shadow(0_0_0.5px_rgba(0,0,0,0.4))_drop-shadow(0_24px_60px_rgba(20,40,38,0.18))]";

const Hero = ({ release }: { release: Release }) => (
  <section className="overflow-x-clip px-6 pt-8 pb-20 sm:px-10 sm:pt-12 sm:pb-28">
    <div className="mx-auto max-w-[1200px]">
      <SiteHeader />

      <h1
        className="display mt-6 max-w-[17ch] text-balance sm:mt-14"
        style={{
          fontSize: "clamp(42px, 7.4vw, 96px)",
          letterSpacing: "-0.04em",
          lineHeight: 0.98,
          // The S has a small side bearing; this lines its edge up with the
          // paragraph below.
          marginLeft: "-0.03em",
        }}
      >
        See what’s out of date in every project on your Mac
      </h1>

      <p className="lead mt-7 max-w-[56ch] text-pretty">
        Monogrove scans all your JavaScript projects at once for outdated
        packages and known security problems. Pick what to update, and check
        every command before it runs.
      </p>

      <div className="prose mt-8 flex flex-wrap items-center gap-x-6 gap-y-3">
        <DownloadLink
          href={release.downloadUrl}
          version={release.version}
          className="d1-link bg-ink text-bg hover:bg-teal-deep inline-flex min-h-12 items-center rounded-md px-5 font-semibold"
        >
          Download for Mac
        </DownloadLink>
        <a
          href="#install"
          className="d1-link text-ink inline-flex min-h-11 items-center underline underline-offset-4"
        >
          Install with Homebrew
        </a>
        <p>Free. Requires macOS 26 or later.</p>
      </div>

      {/* On a phone the window runs off the right edge, so its list stays
          large enough to read. */}
      <div className="mt-12 w-[190%] sm:mt-16 sm:w-full">
        <AppPicture
          alt="Monogrove listing outdated packages beside the projects that use each TypeScript version, with the commands that would update them."
          className={`h-auto w-full select-none ${WINDOW_SHADOW}`}
          eager
          height={1640}
          name="app"
          sizes="(max-width: 640px) 190vw, (max-width: 1280px) 100vw, 1200px"
          width={2080}
        />
      </div>
    </div>
  </section>
);

const Security = () => (
  <section className="bg-bg-2 overflow-clip px-6 pt-16 sm:px-10 sm:pt-24">
    <div className="mx-auto max-w-[1200px]">
      <div className="grid gap-x-8 gap-y-4 md:grid-cols-2 md:items-end">
        <h2 className="title max-w-[16ch]">
          Find security problems and what fixes them
        </h2>
        <p className="prose max-w-[56ch] text-pretty">
          Monogrove checks the packages you installed, and the packages those
          depend on, against the OSV.dev database. For each problem you see
          which projects it reaches, how it got there and the nearest version
          that fixes it.
        </p>
      </div>
      {/* On a phone the list slides off the left edge, so the fix shows. */}
      <div className="mt-10 -ml-[43%] w-[190%] sm:mt-14 sm:ml-0 sm:w-full">
        <AppPicture
          alt="A critical problem in next 14.2.3, the version that fixes it, and the two projects it reaches."
          className={`block h-auto w-full select-none ${WINDOW_SHADOW}`}
          height={972}
          name="security"
          sizes="(max-width: 640px) 190vw, (max-width: 1280px) 100vw, 1200px"
          width={2560}
        />
      </div>
    </div>
  </section>
);

const UPDATE_CHOICES = [
  ["Fix", "The nearest version without known security problems."],
  ["Range", "The newest version your package.json already allows."],
  ["Next", "One major version up."],
  ["Latest", "The newest release."],
] as const;

const Plan = () => (
  <section className="px-6 py-20 sm:px-10 sm:py-28">
    <div className="mx-auto grid max-w-[1200px] items-center gap-x-8 gap-y-12 md:grid-cols-2">
      <div>
        <h2 className="title max-w-[14ch]">Check the plan before it runs</h2>
        <p className="prose mt-4 max-w-[48ch] text-pretty">
          Choose how far to move, then read the exact command for each project.
          Nothing changes until you confirm.
        </p>
        <dl className="mt-10 max-w-[48ch]">
          {UPDATE_CHOICES.map(([name, meaning]) => (
            <div
              key={name}
              className="border-line grid grid-cols-[5rem_1fr] gap-x-4 border-t py-3.5"
            >
              <dt className="prose text-ink font-semibold">{name}</dt>
              <dd className="prose text-pretty">{meaning}</dd>
            </div>
          ))}
        </dl>
      </div>
      <div className="border-line-strong mx-auto w-full max-w-[440px] overflow-hidden rounded-md border md:mr-0">
        <AppPicture
          alt="An update plan listing the pnpm command for each project that would move to TypeScript 7.1.2."
          className="block h-auto w-full select-none"
          height={1167}
          name="plan"
          sizes="440px"
          width={678}
        />
      </div>
    </div>
  </section>
);

const Terminal = () => (
  <section className="night overflow-clip px-6 pt-16 sm:px-10 sm:pt-24">
    <div className="mx-auto max-w-[1200px]">
      <div className="grid gap-x-8 gap-y-6 md:grid-cols-2 md:items-end">
        <div>
          <h2 className="title">Or stay in your terminal</h2>
          <p className="prose mt-4 max-w-[48ch] text-pretty">
            Homebrew adds a <code>monogrove</code> command that runs the same
            scan. Browse it with the keyboard, or ask for JSON to use in a
            script.
          </p>
        </div>
        <pre className="mono text-ink-soft leading-loose whitespace-pre-wrap">
          {`monogrove
monogrove outdated --json
monogrove update typescript --all --dry-run`}
        </pre>
      </div>
      {/* The picture's empty last rows sit below the section's edge. */}
      <div className="mt-10 aspect-[2560/1420] w-[190%] overflow-hidden sm:mt-14 sm:w-full">
        <Image
          src="/hero/terminal.png"
          alt="Monogrove in a terminal, listing outdated packages beside the projects that use each TypeScript version."
          width={2560}
          height={1640}
          sizes="(max-width: 640px) 190vw, (max-width: 1280px) 100vw, 1200px"
          draggable={false}
          className="border-line-strong h-auto w-full rounded-t-xl border select-none"
        />
      </div>
    </div>
  </section>
);

const Fact = ({ children, name }: { children: string; name: string }) => (
  <div>
    <dt className="heading">{name}</dt>
    <dd className="prose mt-2 max-w-[42ch] text-pretty">{children}</dd>
  </div>
);

const Facts = () => (
  <section className="px-6 pt-20 sm:px-10 sm:pt-28">
    <dl className="mx-auto grid max-w-[1200px] gap-x-8 gap-y-10 md:grid-cols-3">
      <Fact name="npm, pnpm, Yarn and Bun">
        Reads each lockfile for the versions installed, in single projects and
        monorepos.
      </Fact>
      <Fact name="Your files stay put">
        Nothing from your projects is uploaded, and there’s no account to make.
      </Fact>
      <Fact name="Private packages stay private">
        Their names are never sent for a security check unless you allow it.
      </Fact>
    </dl>
  </section>
);

const InstallSection = ({ release }: { release: Release }) => (
  <section id="install" className="scroll-mt-8 px-6 py-20 sm:px-10 sm:py-28">
    <div className="mx-auto max-w-[1200px]">
      <h2 className="title mb-8">Install</h2>
      <div className="grid gap-8 md:grid-cols-2">
        <article className="border-line-strong bg-panel rounded-md border p-5 sm:p-6">
          <h3 className="heading">Homebrew</h3>
          <p className="prose mt-2 text-pretty">
            Installs the Mac app and adds the <code>monogrove</code> command to
            your terminal.
          </p>
          <CopyInstall />
        </article>
        <article className="border-line-strong bg-panel rounded-md border p-5 sm:p-6">
          <h3 className="heading">Direct download</h3>
          <p className="prose mt-2 text-pretty">
            The Mac app on its own, signed and notarised by Apple. Open the disk
            image and drag Monogrove to Applications.
          </p>
          <DownloadLink
            href={release.downloadUrl}
            version={release.version}
            className="prose d1-link text-teal-deep mt-3 inline-flex min-h-11 items-center underline underline-offset-4"
          >
            Download Monogrove {release.version}
          </DownloadLink>
        </article>
      </div>
    </div>
  </section>
);

export default async function HomePage() {
  const release = await readLatestRelease();

  return (
    <SitePageShell>
      <Hero release={release} />
      <Security />
      <Plan />
      <Terminal />
      <Facts />
      <InstallSection release={release} />
    </SitePageShell>
  );
}
