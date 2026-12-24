import type { Metadata } from "next";
import { Geist_Mono } from "next/font/google";

import "./globals.css";

// Used only for commands and code; everything else is the system sans.
// next/font self-hosts and preloads it, so there is no external request.
const mono = Geist_Mono({
  display: "swap",
  subsets: ["latin"],
  // Not `--font-mono`: that name is Tailwind's own theme token, which
  // globals.css maps onto this one via `@theme inline`.
  variable: "--font-geist-mono",
});

const title =
  "Monogrove: find outdated and vulnerable npm packages on your Mac";

const description =
  "A free Mac app and terminal command that finds outdated packages and known security problems across all your npm, pnpm, Yarn and Bun projects at once.";

const url = "https://monogrove.com";

export const metadata: Metadata = {
  alternates: {
    canonical: "/",
  },
  description,
  icons: {
    apple: [{ sizes: "1024x1024", type: "image/png", url: "/icon.png" }],
    icon: [
      { sizes: "1024x1024", type: "image/png", url: "/icon.png" },
      { sizes: "512x512", type: "image/png", url: "/icon.png" },
      { sizes: "192x192", type: "image/png", url: "/icon.png" },
      { sizes: "32x32", type: "image/png", url: "/icon.png" },
    ],
  },
  metadataBase: new URL(url),
  openGraph: {
    description,
    images: [
      {
        alt: "Monogrove app window beneath the headline: See what’s out of date in every project on your Mac.",
        height: 630,
        url: "/share-image",
        width: 1200,
      },
      {
        alt: "Monogrove app icon.",
        height: 1024,
        url: "/icon.png",
        width: 1024,
      },
    ],
    title,
    type: "website",
    url,
  },
  other: {
    "og:logo": "https://monogrove.com/icon.png",
  },
  title,
  twitter: {
    card: "summary_large_image",
    description,
    images: [
      {
        alt: "Monogrove app window beneath the headline: See what’s out of date in every project on your Mac.",
        url: "/share-image",
      },
    ],
    title,
  },
};

const productJsonLd = {
  "@context": "https://schema.org",
  "@type": "SoftwareApplication",
  applicationCategory: "DeveloperApplication",
  description,
  name: "Monogrove",
  offers: {
    "@type": "Offer",
    price: "0",
    priceCurrency: "GBP",
  },
  operatingSystem: "macOS 26.0 or later",
  url,
};

export default function RootLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  return (
    <html className={mono.variable} lang="en">
      {/* `antialiased` enables -webkit-font-smoothing on macOS/iOS so
          system text renders without the pixel crunch the default would
          impose. It's also part of the `letsgo` checklist. */}
      <body className="antialiased">
        <script
          type="application/ld+json"
          // oxlint-disable-next-line react-doctor/no-danger -- static, non-user JSON-LD; the standard Next.js pattern for structured data. Rendering as a text child would let React entity-escape and corrupt the JSON.
          dangerouslySetInnerHTML={{ __html: JSON.stringify(productJsonLd) }}
        />
        {children}
      </body>
    </html>
  );
}
