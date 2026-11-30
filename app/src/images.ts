import type { ImagePickerAsset } from 'expo-image-picker';

import type { AnalysisImageInput } from './api/types';

/** Server-side cap shared by /analysis/images and /analysis/transcribe. */
export const MAX_ANALYSIS_IMAGES = 10;

const MEDIA_TYPES = ['image/jpeg', 'image/png', 'image/webp', 'image/gif'] as const;
export type MediaType = (typeof MEDIA_TYPES)[number];

function extensionOf(name: string): string {
  const dot = name.lastIndexOf('.');
  return dot === -1 ? '' : name.slice(dot + 1).toLowerCase();
}

/** Resolve the wire media_type: the picker's mimeType when whitelisted, else the file extension, else jpeg. */
export function mediaTypeFor(asset: ImagePickerAsset): MediaType {
  const mime = asset.mimeType ?? '';
  if ((MEDIA_TYPES as readonly string[]).includes(mime)) return mime as MediaType;
  const ext = extensionOf(asset.fileName ?? asset.uri);
  const byExt: Record<string, MediaType> = {
    jpg: 'image/jpeg',
    jpeg: 'image/jpeg',
    png: 'image/png',
    webp: 'image/webp',
    gif: 'image/gif',
  };
  return byExt[ext] ?? 'image/jpeg';
}

/** Picker assets only carry usable bytes when base64 was requested; null means skip it. */
export function assetToImageInput(asset: ImagePickerAsset): AnalysisImageInput | null {
  if (typeof asset.base64 !== 'string' || asset.base64.length === 0) return null;
  return { base64: asset.base64, media_type: mediaTypeFor(asset) };
}
