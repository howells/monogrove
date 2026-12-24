import { readFile } from "node:fs/promises";
import path from "node:path";

/**
 * Reads release data from public/appcast.xml, on the server only. The in-app
 * updater and Homebrew's livecheck read the same file, so /changelog can't
 * drift from them.
 *
 * Node has no DOMParser, and the feed is ours and has one known shape, so a
 * small reader is enough. Every required field is checked, and a malformed
 * feed fails the build.
 *
 * Everything returned is plain text. The feed's inline markup (<strong>, <code>,
 * <em>) is stripped, so the page never needs dangerouslySetInnerHTML.
 */

export interface ReleaseNoteSection {
  /** e.g. "What's new", "Improvements", "Bug fixes", "Notes". */
  heading: string;
  items: string[];
}

export interface Release {
  /** e.g. "0.3.0" */
  version: string;
  /** The feed's own item title, e.g. "Version 0.3.0". */
  title: string;
  /** ISO 8601, for the <time datetime> attribute. */
  publishedAt: string;
  /** Human label, e.g. "1 August 2026". */
  publishedLabel: string;
  /** Minimum macOS, e.g. "26.0". */
  minimumSystemVersion: string;
  downloadUrl: string;
  downloadBytes: number;
  sections: ReleaseNoteSection[];
}

const APPCAST_PATH = path.join(process.cwd(), "public", "appcast.xml");

// A comment in the feed mentions <item> and <channel>, so comments are removed
// before anything is matched. That also drops comments inside a CDATA
// description, which is flattened to plain text anyway.
const COMMENT_RE = /<!--[\s\S]*?-->/gu;
const ITEM_RE = /<item>(?<body>[\s\S]*?)<\/item>/gu;

const SECTION_RE =
  /<h2>(?<heading>[\s\S]*?)<\/h2>\s*<ul>(?<list>[\s\S]*?)<\/ul>/gu;

const LIST_ITEM_RE = /<li>(?<item>[\s\S]*?)<\/li>/gu;

const DESCRIPTION_RE =
  /<description>\s*<!\[CDATA\[(?<cdata>[\s\S]*?)\]\]>\s*<\/description>/u;

const ENCLOSURE_RE = /<enclosure\b(?<attributes>[^>]*?)\/?>/u;
const VERSION_RE = /^\d+(?:\.\d+)*$/u;
const ENTITY_RE = /&(?<ref>#x?[0-9a-f]+|[a-z]+);/giu;
const BREAK_RE = /<br\s*\/?>/giu;
const TAG_RE = /<[^>]*>/gu;
const WHITESPACE_RE = /\s+/gu;

const NAMED_ENTITIES = new Map<string, string>([
  ["amp", "&"],
  ["apos", "'"],
  ["gt", ">"],
  ["lt", "<"],
  ["nbsp", " "],
  ["quot", '"'],
]);

// Hoisted: constructing a formatter is expensive and this one never varies.
// UTC so the label is stable regardless of where the build runs.
const DATE_FORMAT = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "long",
  timeZone: "UTC",
  year: "numeric",
});

const MAX_CODE_POINT = 0x10_ff_ff;

const decodeEntities = (text: string): string =>
  text.replaceAll(ENTITY_RE, (whole: string, ref: string) => {
    if (!ref.startsWith("#")) {
      return NAMED_ENTITIES.get(ref.toLowerCase()) ?? whole;
    }

    const isHex = ref[1]?.toLowerCase() === "x";

    const code = isHex
      ? Number.parseInt(ref.slice(2), 16)
      : Math.trunc(Number(ref.slice(1)));

    return Number.isInteger(code) && code > 0 && code <= MAX_CODE_POINT
      ? String.fromCodePoint(code)
      : whole;
  });

/**
 * Flattens the feed's inline markup to plain text. Tags are stripped before
 * entities are decoded, because decoding first could produce new angle brackets.
 */
const toPlainText = (html: string): string =>
  decodeEntities(html.replaceAll(BREAK_RE, " ").replaceAll(TAG_RE, ""))
    .replaceAll(WHITESPACE_RE, " ")
    .trim();

const fail = (where: string, problem: string): never => {
  throw new Error(`public/appcast.xml — ${where}: ${problem}`);
};

const readTag = (xml: string, tag: string): string | null => {
  const value = new RegExp(`<${tag}>(?<value>[\\s\\S]*?)</${tag}>`, "u").exec(
    xml
  )?.groups?.value;

  if (value === undefined) {
    return null;
  }

  const text = toPlainText(value);

  return text.length > 0 ? text : null;
};

const readAttribute = (attributes: string, name: string): string | null => {
  const raw = new RegExp(`\\b${name}\\s*=\\s*"(?<value>[^"]*)"`, "u").exec(
    attributes
  )?.groups?.value;

  const value = raw?.trim();

  return value !== undefined && value.length > 0 ? value : null;
};

const parseSections = (
  description: string,
  where: string
): ReleaseNoteSection[] => {
  const sections: ReleaseNoteSection[] = [];

  for (const match of description.matchAll(SECTION_RE)) {
    const heading = toPlainText(match.groups?.heading ?? "");

    if (heading.length === 0) {
      fail(where, "a release-note section has an empty <h2> heading");
    }

    const items: string[] = [];

    for (const listItem of (match.groups?.list ?? "").matchAll(LIST_ITEM_RE)) {
      const text = toPlainText(listItem.groups?.item ?? "");

      if (text.length > 0) {
        items.push(text);
      }
    }

    if (items.length === 0) {
      fail(
        where,
        `release-note section "${heading}" has no non-empty <li> entries`
      );
    }

    sections.push({ heading, items });
  }

  if (sections.length === 0) {
    fail(where, "description contains no <h2> + <ul> release-note sections");
  }

  return sections;
};

interface Download {
  downloadBytes: number;
  downloadUrl: string;
}

const parseEnclosure = (xml: string, where: string): Download => {
  const attributes =
    ENCLOSURE_RE.exec(xml)?.groups?.attributes ??
    fail(where, "missing <enclosure> element");

  const downloadUrl =
    readAttribute(attributes, "url") ??
    fail(where, "<enclosure> has no url attribute");

  if (!downloadUrl.startsWith("https://")) {
    fail(where, `<enclosure> url "${downloadUrl}" is not https`);
  }

  const downloadBytes = Number(readAttribute(attributes, "length"));

  if (!Number.isInteger(downloadBytes) || downloadBytes <= 0) {
    fail(
      where,
      "<enclosure> length attribute is missing or not a positive integer"
    );
  }

  return { downloadBytes, downloadUrl };
};

const parseItem = (xml: string, index: number): Release => {
  const title =
    readTag(xml, "title") ?? fail(`item ${index + 1}`, "missing <title>");

  const where = `item ${index + 1} (${title})`;

  const version =
    readTag(xml, "sparkle:shortVersionString") ??
    fail(where, "missing <sparkle:shortVersionString>");

  if (!VERSION_RE.test(version)) {
    fail(
      where,
      `<sparkle:shortVersionString> "${version}" is not a dotted version number`
    );
  }

  const pubDate = readTag(xml, "pubDate") ?? fail(where, "missing <pubDate>");
  const published = new Date(pubDate);

  if (Number.isNaN(published.getTime())) {
    fail(where, `<pubDate> "${pubDate}" is not a parseable date`);
  }

  const minimumSystemVersion =
    readTag(xml, "sparkle:minimumSystemVersion") ??
    fail(where, "missing <sparkle:minimumSystemVersion>");

  const description =
    DESCRIPTION_RE.exec(xml)?.groups?.cdata ??
    fail(where, "missing CDATA <description>");

  return {
    ...parseEnclosure(xml, where),
    minimumSystemVersion,
    publishedAt: published.toISOString(),
    publishedLabel: DATE_FORMAT.format(published),
    sections: parseSections(description, where),
    title,
    version,
  };
};

/** Newest release first. Every historical item in the feed is preserved. */
export const readReleases = async (): Promise<Release[]> => {
  const raw = await readFile(APPCAST_PATH, "utf-8");
  const xml = raw.replaceAll(COMMENT_RE, "");

  const items = [...xml.matchAll(ITEM_RE)].map((match, index) =>
    parseItem(match.groups?.body ?? "", index)
  );

  if (items.length === 0) {
    throw new Error(
      "public/appcast.xml — no <item> elements found; the feed is empty or malformed"
    );
  }

  return items.toSorted(
    (a, b) => Date.parse(b.publishedAt) - Date.parse(a.publishedAt)
  );
};

/** The release the homepage offers: the first one the feed lists by date. */
export const readLatestRelease = async (): Promise<Release> => {
  const [latest] = await readReleases();

  return latest ?? fail("feed", "no releases");
};

/** e.g. 12742613 → "12.7 MB". Decimal MB, matching how macOS reports sizes. */
export const formatDownloadSize = (bytes: number): string =>
  `${(bytes / 1_000_000).toFixed(1)} MB`;
