import { getImageProps } from "next/image";

/**
 * AppPicture — a picture of the app that follows the reader's light or dark
 * setting. `<picture>` rather than two `<Image>`s, so only one is downloaded.
 */
export const AppPicture = ({
  alt,
  className,
  eager = false,
  height,
  name,
  sizes,
  width,
}: {
  alt: string;
  className?: string;
  eager?: boolean;
  height: number;
  name: "app" | "plan" | "security";
  sizes: string;
  width: number;
}) => {
  const shared = { alt, height, sizes, width };

  const { props: dark } = getImageProps({
    ...shared,
    src: `/hero/${name}-dark.png`,
  });

  const { props: light } = getImageProps({
    ...shared,
    fetchPriority: eager ? "high" : "auto",
    loading: eager ? "eager" : "lazy",
    src: `/hero/${name}-light.png`,
  });

  return (
    <picture>
      <source
        media="(prefers-color-scheme: dark)"
        sizes={dark.sizes}
        srcSet={dark.srcSet}
      />
      {/* oxlint-disable-next-line react-doctor/nextjs-no-img-element -- getImageProps has already optimised it; `Image` cannot sit inside `picture` */}
      <img {...light} alt={alt} className={className} draggable={false} />
    </picture>
  );
};
