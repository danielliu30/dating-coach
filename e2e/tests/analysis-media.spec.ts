import { expect, test } from '@playwright/test';
import { deflateSync } from 'node:zlib';

import { api } from '../helpers/api';
import { makeAccount, signUpAndVerify } from '../helpers/signUpAndVerify';
import { button } from '../helpers/ui';

/**
 * Covers the image features added to the Analyse flow: POST /analysis/images
 * (photo feedback) and POST /analysis/transcribe (screenshot import), plus the
 * two screens that drive them. Runs against the heuristic analyzers, so the
 * transcribe read deterministically returns the "nothing read" warning.
 */

// --- minimal PNG encoder: a solid-colour image big enough to pass the
// heuristic clarity check (short side >= 360 of MIN_SHORT_SIDE 600 * 0.6) ---

const CRC_TABLE = (() => {
  const table = new Uint32Array(256);
  for (let n = 0; n < 256; n++) {
    let c = n;
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    table[n] = c >>> 0;
  }
  return table;
})();

function crc32(buf: Buffer): number {
  let c = 0xffffffff;
  for (const byte of buf) c = CRC_TABLE[(c ^ byte) & 0xff]! ^ (c >>> 8);
  return (c ^ 0xffffffff) >>> 0;
}

function pngChunk(type: string, data: Buffer): Buffer {
  const length = Buffer.alloc(4);
  length.writeUInt32BE(data.length);
  const body = Buffer.concat([Buffer.from(type, 'ascii'), data]);
  const crc = Buffer.alloc(4);
  crc.writeUInt32BE(crc32(body));
  return Buffer.concat([length, body, crc]);
}

/** A valid `width`x`height` RGB PNG (no filters, one solid colour per row). */
function pngFixture(width: number, height: number): Buffer {
  const signature = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr[8] = 8; // bit depth
  ihdr[9] = 2; // colour type: truecolour RGB
  const row = Buffer.alloc(1 + width * 3);
  for (let x = 0; x < width; x++) {
    row[1 + x * 3] = 190;
    row[2 + x * 3] = 120;
    row[3 + x * 3] = 90;
  }
  const raw = Buffer.concat(Array.from({ length: height }, () => row));
  return Buffer.concat([
    signature,
    pngChunk('IHDR', ihdr),
    pngChunk('IDAT', deflateSync(raw)),
    pngChunk('IEND', Buffer.alloc(0)),
  ]);
}

const PNG = pngFixture(400, 400);
const PNG_BASE64 = PNG.toString('base64');

test('photo feedback and screenshot import work end-to-end', async ({ context }) => {
  const account = makeAccount('analysis-media', 'user');
  const { page, token } = await signUpAndVerify(context, account);

  await test.step('POST /analysis/images returns per-photo verdicts', async () => {
    const res = await api<{
      model_version: string;
      images: { index: number; clarity_score: number; is_clear: boolean; feedback: string }[];
      overall: { summary: string; strengths: string[]; improvements: string[] };
    }>('POST', '/analysis/images', {
      token,
      body: {
        images: [{ base64: PNG_BASE64, media_type: 'image/png' }],
        preferences: 'someone kind',
      },
    });
    expect(res.status).toBe(200);
    expect(res.body?.model_version).toContain('image-');
    expect(res.body?.images).toHaveLength(1);
    expect(res.body?.images[0]?.clarity_score).toBeGreaterThanOrEqual(0.6);
    expect(res.body?.images[0]?.is_clear).toBe(true);
    expect(res.body?.overall.summary).toContain('1 of 1');
  });

  await test.step('POST /analysis/transcribe returns the heuristic empty read', async () => {
    const res = await api<{
      model_version: string;
      messages: unknown[];
      warning: string | null;
    }>('POST', '/analysis/transcribe', {
      token,
      body: { images: [{ base64: PNG_BASE64, media_type: 'image/png' }], platform: 'hinge' },
    });
    expect(res.status).toBe(200);
    expect(res.body?.model_version).toContain('chat-transcribe-');
    expect(res.body?.messages).toEqual([]);
    expect(res.body?.warning).toContain('No chat messages could be read');
  });

  await test.step('both routes require a session and validate input', async () => {
    const image = { base64: PNG_BASE64, media_type: 'image/png' };
    expect((await api('POST', '/analysis/images', { body: { images: [image] } })).status).toBe(401);
    expect((await api('POST', '/analysis/transcribe', { body: { images: [image] } })).status).toBe(401);
    expect(
      (await api('POST', '/analysis/images', { token, body: { images: [{ ...image, media_type: 'image/tiff' }] } })).status,
    ).toBe(400);
    expect((await api('POST', '/analysis/transcribe', { token, body: { images: [] } })).status).toBe(400);
  });

  await test.step('photo feedback screen picks a photo and shows verdicts', async () => {
    await page.goto('/analyse/photos');
    await expect(page.getByText('Analyse your photos')).toBeVisible();
    const [chooser] = await Promise.all([
      page.waitForEvent('filechooser'),
      button(page, 'Choose photos').click(),
    ]);
    await chooser.setFiles({ name: 'me.png', mimeType: 'image/png', buffer: PNG });
    await expect(page.getByLabel('Remove photo 1')).toBeVisible();

    await button(page, 'Get feedback').click();
    await expect(page.getByText('The set')).toBeVisible({ timeout: 30_000 });
    await expect(page.getByText('67%').first()).toBeVisible();
    await expect(page.getByText(/1 of 1 inspected photos pass/)).toBeVisible();
  });

  await test.step('screenshot import surfaces the nothing-read warning', async () => {
    await page.goto('/analyse');
    const [chooser] = await Promise.all([
      page.waitForEvent('filechooser'),
      button(page, 'Import from screenshot').click(),
    ]);
    await chooser.setFiles({ name: 'chat.png', mimeType: 'image/png', buffer: PNG });
    await expect(page.getByText(/No chat messages could be read/)).toBeVisible({ timeout: 30_000 });
  });
});
