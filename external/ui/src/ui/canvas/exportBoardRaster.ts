import { objectUrlBlob } from "../files/objectUrl";
import type { Rect } from "./camera";

const MAX_PNG_PIXELS = 16_000_000;
const MAX_PNG_SIDE = 8192;
const MAX_IMAGE_SOURCE = 4 * 1024 * 1024;
const MAX_IMAGE_PIXELS = 2_000_000;
const MAX_IMAGE_SIDE = 1536;
const MAX_RASTER_PIXELS = 8_000_000;
const MAX_RASTER_CHARS = 12 * 1024 * 1024;
const MAX_IMAGES = 64;
const imageType = /^image\/(?:png|jpeg|gif|webp|avif|bmp|svg\+xml)(?:;|$)/i;
const inlineImage =
  /^data:(image\/(?:png|jpeg|gif|webp|avif|bmp|svg\+xml))(?:;charset=utf-8)?(?:;base64)?,/i;

export function pixelSize(
  width: number,
  height: number,
  side = MAX_PNG_SIDE,
  pixels = MAX_PNG_PIXELS,
) {
  const scale = Math.min(
    1,
    side / width,
    side / height,
    Math.sqrt(pixels / width / height),
  );
  return {
    width: Math.max(1, Math.floor(width * scale)),
    height: Math.max(1, Math.floor(height * scale)),
  };
}

export function loadExportImage(
  source: string,
  timeout = 3000,
): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const image = new Image();
    const finish = (ok: boolean) => {
      clearTimeout(timer);
      image.removeEventListener("load", loaded);
      image.removeEventListener("error", failed);
      if (ok) resolve(image);
      else {
        image.removeAttribute?.("src");
        reject(new Error("Canvas export image could not be decoded"));
      }
    };
    const loaded = () => finish(true);
    const failed = () => finish(false);
    const timer = setTimeout(failed, timeout);
    image.addEventListener("load", loaded);
    image.addEventListener("error", failed);
    image.src = source;
  });
}

function localSource(source: string): boolean {
  if (!source || source.length > MAX_IMAGE_SOURCE) return false;
  if (inlineImage.test(source)) return true;
  if (!source.startsWith("blob:")) return false;
  const blob = objectUrlBlob(source);
  return !!blob && blob.size <= MAX_IMAGE_SOURCE && imageType.test(blob.type);
}

export class ExportRaster {
  #deadline = performance.now() + 8000;
  #count = 0;
  #pixels = MAX_RASTER_PIXELS;
  #chars = MAX_RASTER_CHARS;

  async fromImage(image: HTMLImageElement, box: Rect): Promise<string | null> {
    const source = image.currentSrc || image.src;
    if (!localSource(source) || !this.#next()) return null;
    try {
      if (!image.complete || !image.naturalWidth)
        image = await this.#load(source);
      return this.#draw(image, box);
    } catch {
      return null;
    }
  }

  async fromBackground(source: string, box: Rect) {
    if (!localSource(source) || !this.#next()) return null;
    try {
      const image = await this.#load(source);
      const href = this.#draw(image, box);
      return href
        ? { href, width: image.naturalWidth, height: image.naturalHeight }
        : null;
    } catch {
      return null;
    }
  }

  async fromSketch(source: string, box: Rect): Promise<string | null> {
    if (!this.#next() || source.length > MAX_IMAGE_SOURCE / 4) return null;
    try {
      const image = await this.#load(
        `data:image/svg+xml;charset=utf-8,${encodeURIComponent(source)}`,
      );
      return this.#draw(image, box);
    } catch {
      return null;
    }
  }

  #next(): boolean {
    return (
      performance.now() < this.#deadline &&
      this.#count++ < MAX_IMAGES &&
      this.#pixels > 0 &&
      this.#chars > 0
    );
  }

  #load(source: string) {
    return loadExportImage(
      source,
      Math.max(0, Math.min(3000, this.#deadline - performance.now())),
    );
  }

  #draw(image: HTMLImageElement, box: Rect): string | null {
    const w = image.naturalWidth;
    const h = image.naturalHeight;
    if (!(w > 0 && h > 0) || w > 32768 || h > 32768 || w * h > 64_000_000)
      return null;
    const scale = Math.min(1, box.width / w, box.height / h);
    const { width, height } = pixelSize(
      w * scale,
      h * scale,
      MAX_IMAGE_SIDE,
      MAX_IMAGE_PIXELS,
    );
    const pixels = width * height;
    if (pixels > this.#pixels) return null;
    this.#pixels -= pixels;
    const canvas = document.createElement("canvas");
    canvas.width = width;
    canvas.height = height;
    try {
      const context = canvas.getContext("2d");
      if (!context) return null;
      context.drawImage(image, 0, 0, width, height);
      // A redirected/tainted image fails here; do not emit its source URL.
      const data = canvas.toDataURL("image/png");
      if (
        !data.startsWith("data:image/png;base64,") ||
        data.length > this.#chars
      )
        return null;
      this.#chars -= data.length;
      return data;
    } finally {
      canvas.width = canvas.height = 0;
    }
  }
}
