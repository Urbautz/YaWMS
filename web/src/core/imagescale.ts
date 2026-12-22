// Scales images that are over the server's limit (package document:
// MaxImageSize) down in the browser, before they are uploaded.
//
// The format stays: a PNG remains a PNG, with its transparency, and loses
// only pixels; so do JPEG and WebP. Browsers cannot write GIF and BMP (and
// Safari not WebP), so those become PNG, an animated GIF its first frame.
// The browser turns photos upright as their camera noted (EXIF); other
// metadata, such as the place, is not kept.

/** The largest file, in bytes (document.MaxSize): 25 MB. */
export const maxFileSize = 25 * 1024 * 1024;
/** The largest image, in bytes (document.MaxImageSize): 5 MB. */
export const maxImageSize = 5 * 1024 * 1024;

/** The largest canvas every browser can handle (iOS Safari: 16 megapixels). */
const maxPixels = 4096 * 4096;
const maxSteps = 12;

/** The type to write an image of type as. */
export function targetType(type: string): string {
  return type === "image/jpeg" || type === "image/webp" ? type : "image/png";
}

/**
 * The scale (1: full size) to try first for an image of width × height that
 * takes size bytes. JPEG and WebP often fit at full size once compressed
 * anew; a PNG does not get smaller without losing pixels.
 */
export function firstScale(type: string, width: number, height: number, size: number, max: number): number {
  const canvas = Math.sqrt(maxPixels / (width * height));
  const pixels = type === "image/png" ? Math.sqrt(max / size) : 1;
  return Math.min(1, canvas, pixels);
}

/** The next scale to try after scale gave size bytes: the size goes with the number of pixels, roughly. */
export function nextScale(scale: number, size: number, max: number): number {
  return scale * Math.min(0.9, Math.sqrt(max / size) * 0.97);
}

/** name with the extension of type, if it has another one. */
export function nameFor(name: string, type: string): string {
  const exts: Record<string, string[]> = { "image/jpeg": ["jpg", "jpeg"], "image/webp": ["webp"], "image/png": ["png"] };
  const want = exts[type];
  const dot = name.lastIndexOf(".");
  const ext = dot < 0 ? "" : name.slice(dot + 1).toLowerCase();
  if (!want || want.includes(ext)) return name;
  return `${dot < 0 ? name : name.slice(0, dot)}.${want[0]}`;
}

/** Scales the image file, of the given type, down to at most max bytes. Throws if the browser cannot read it. */
export async function scaleImage(file: Blob, name: string, type: string, max = maxImageSize): Promise<{ blob: Blob; name: string }> {
  const bitmap = await createImageBitmap(file, { imageOrientation: "from-image" });
  try {
    const target = targetType(type);
    let scale = firstScale(type, bitmap.width, bitmap.height, file.size, max);
    for (let step = 0; step < maxSteps; step++) {
      const canvas = document.createElement("canvas");
      canvas.width = Math.max(1, Math.round(bitmap.width * scale));
      canvas.height = Math.max(1, Math.round(bitmap.height * scale));
      const ctx = canvas.getContext("2d");
      if (!ctx) break;
      ctx.imageSmoothingQuality = "high";
      ctx.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
      const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, target, 0.88));
      canvas.width = canvas.height = 0; // frees its memory at once (iOS)
      if (!blob) break;
      // blob.type is what the browser really wrote: PNG where it cannot write target.
      if (blob.size <= max) return { blob, name: nameFor(name, blob.type) };
      scale = nextScale(scale, blob.size, max);
    }
  } finally {
    bitmap.close();
  }
  throw new Error("the image could not be scaled down");
}
