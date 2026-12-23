import { ImageLightbox } from "./ImageLightbox";
import { useApiImageSrc } from "../env/apiImage";

// A relay displays a blob URL. Only a trusted React caller can associate the
// original session path with that element, never a data attribute in Markdown.
const originals = new WeakMap<
  HTMLImageElement,
  { src: string; close?: () => void }
>();
export function originalForMenu(img: HTMLImageElement) {
  return originals.get(img);
}

/**
 * An <img> of an image the server named. Through a relay or any remote
 * environment the bytes come through that environment (useApiImageSrc); until
 * they arrive the image has no src rather than a broken one.
 */
export function ApiImage(props: {
  src: string;
  wallpaperSource?: string | undefined;
  alt: string;
  className: string;
  "data-testid": string;
}) {
  const src = useApiImageSrc(props.src);
  return (
    <img
      ref={(img) => {
        if (img && props.wallpaperSource)
          originals.set(img, { src: props.wallpaperSource });
        else if (img) originals.delete(img);
      }}
      className={props.className}
      alt={props.alt}
      data-testid={props["data-testid"]}
      {...(src ? { src } : {})}
    />
  );
}

/** The original of an image the server named, enlarged, read the same way as its thumbnail. */
export function ApiImageLightbox(props: {
  src: string;
  wallpaperSource?: string | undefined;
  alt: string;
  onClose: () => void;
}) {
  const src = useApiImageSrc(props.src);
  return src ? (
    <ImageLightbox
      key={props.wallpaperSource}
      imageRef={
        props.wallpaperSource
          ? (img) => {
              originals.set(img, {
                src: props.wallpaperSource!,
                close: props.onClose,
              });
            }
          : undefined
      }
      src={src}
      alt={props.alt}
      onClose={props.onClose}
    />
  ) : null;
}
