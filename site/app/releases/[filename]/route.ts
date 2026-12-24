const releaseFilenamePattern = /^Monogrove-\d+\.\d+\.\d+\.dmg$/u;
const versionPattern = /\d+\.\d+\.\d+/u;

const redirectToRelease = (request: Request) => {
  const { pathname } = new URL(request.url);
  const filename = decodeURIComponent(pathname.split("/").pop() ?? "");

  if (!releaseFilenamePattern.test(filename)) {
    return new Response("Not found", { status: 404 });
  }

  const version = versionPattern.exec(filename)?.[0];

  if (version === undefined) {
    return new Response("Not found", { status: 404 });
  }

  return Response.redirect(
    `https://github.com/howells/monogrove-releases/releases/download/v${version}/${filename}`,
    302
  );
};

export const GET = (request: Request) => redirectToRelease(request);
export const HEAD = (request: Request) => redirectToRelease(request);
