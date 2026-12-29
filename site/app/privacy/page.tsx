import type { Metadata } from "next";

import { SiteHeader } from "../_components/site-header";
import { SitePageShell } from "../_components/site-page-shell";

/**
 * /privacy: what Monogrove sends, where, and why.
 *
 * Written against the actual code paths. When one of these changes, change the
 * matching section: package lookups in internal/registry/registry.go, release
 * notes in internal/registry/releases.go, security
 * advisories in internal/advisory/advisory.go (what may be asked about is
 * decided by registry.AdvisoryLookupSkipReason), and update checks in
 * internal/appcast/appcast.go.
 */

const description =
  "What Monogrove sends and what it doesn't. Your project files and update plans stay on your Mac, and private package names are never sent for security checks.";

export const metadata: Metadata = {
  alternates: {
    canonical: "/privacy",
  },
  description,
  openGraph: {
    description,
    title: "Privacy · Monogrove",
    type: "website",
    url: "/privacy",
  },
  title: "Privacy · Monogrove",
};

const Section = ({
  children,
  label,
}: {
  children: React.ReactNode;
  label: string;
}) => (
  <section className="border-line-strong border-t border-dashed pt-6 pb-12 md:grid md:grid-cols-12 md:gap-x-8">
    <h2 className="heading md:col-span-4 lg:col-span-3">{label}</h2>
    <div className="mt-3 grid max-w-[62ch] gap-4 md:col-span-8 md:mt-0 lg:col-span-9">
      {children}
    </div>
  </section>
);

const Body = ({ children }: { children: React.ReactNode }) => (
  <p className="prose text-pretty">{children}</p>
);

/** Every point at which Monogrove talks to something that isn't your Mac. */
const Disclosures = () => (
  <div className="mt-16">
    <Section label="Stays on your Mac">
      <Body>
        Your package files and lockfiles, the folders you choose, your settings
        and the update plans you review are all kept on your Mac. None of them
        are uploaded. There is no Monogrove account and no Monogrove server
        storing your data.
      </Body>
    </Section>

    <Section label="Package lookups">
      <Body>
        To check whether a package is outdated, Monogrove asks a registry which
        versions exist. Public packages are looked up on npm. Packages that your
        settings or a project’s settings send elsewhere are looked up on that
        registry instead. Monogrove sends the package name. It doesn’t send the
        project it came from, the version you have installed or where it is on
        disk.
      </Body>
      <Body>
        If you have a token for a registry, it is only sent to that registry. If
        the registry’s address isn’t secure, Monogrove shows an error and
        doesn’t send the token.
      </Body>
      <Body>
        Packages that come from your own workspace, a folder, a Git repository
        or a direct download aren’t looked up anywhere.
      </Body>
    </Section>

    <Section label="Security advisories">
      <Body>
        Advisories come from OSV.dev, which is asked by package name. Monogrove
        only asks about packages from <code>registry.npmjs.org</code>. If you or
        one of your projects is signed in there, it leaves out names that start
        with a scope, like <code>@acme/ui</code>, because those can be private.
      </Body>
      <Body>
        The names of private packages, and of anything from another registry,
        are never sent to OSV unless you allow it for that package. Monogrove
        lists the ones it skipped.
      </Body>
    </Section>

    <Section label="Release notes">
      <Body>
        For upgrades to public packages, Monogrove asks npm where the package is
        published and reads its release notes from GitHub. GitHub sees which
        package’s page was read, but not your projects or the version you have.
        Private packages are left out here too, unless you allow them.
      </Body>
    </Section>

    <Section label="Update checks">
      <Body>
        The app checks <code>monogrove.com/appcast.xml</code> for new versions.
        That request includes the version you’re running and how it was
        installed: <code>brew</code>, <code>dmg</code> or <code>dev</code>. This
        gives a total count per release from the web server’s access log.
      </Body>
      <Body>
        Monogrove adds nothing to the request that identifies you or your Mac.
        Everyone with the same version and install method sends the same values.
      </Body>
    </Section>

    <Section label="Running updates">
      <Body>
        Updates run through your own package manager (pnpm, npm, Yarn or Bun) on
        your Mac. You see the whole plan first, and nothing runs until you
        confirm it. Those commands talk to whichever registry your project
        already uses, not to Monogrove.
      </Body>
    </Section>

    <Section label="This website">
      <Body>
        monogrove.com counts page visits, download clicks and copies of the
        install commands with PostHog, which stores the counts in the US. Each
        one is sent with the page address, the page that linked to it, and your
        browser, system, screen size, language and time zone.
      </Body>
      <Body>
        It uses no cookies and stores nothing in your browser. PostHog uses your
        IP address to count visitors, then removes it. There are no adverts, and
        no recordings of what you do on the page. The Mac app and command line
        tool have no analytics.
      </Body>
    </Section>

    <Section label="What this can’t cover">
      <Body>
        Monogrove controls what it sends, but it can’t hide the connection
        itself. When it contacts npm, your registry, OSV, GitHub or
        monogrove.com, those services and the network in between can see the
        ordinary metadata of an HTTPS request: your IP address, the time, the
        address contacted and roughly how much was sent.
      </Body>
    </Section>
  </div>
);

export default function PrivacyPage() {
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
            Privacy.
          </h1>

          <p className="lead mt-10 max-w-2xl text-pretty">
            Almost everything Monogrove does happens on your Mac. These are the
            only times it contacts anything else, and what it sends.
          </p>

          <Disclosures />
        </div>
      </section>
    </SitePageShell>
  );
}
