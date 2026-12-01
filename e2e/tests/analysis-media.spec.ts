import { expect, test } from '@playwright/test';

import { api } from '../helpers/api';
import { PNG, PNG_BASE64 } from '../helpers/png';
import { makeAccount, signUpAndVerify } from '../helpers/signUpAndVerify';
import { button } from '../helpers/ui';

/**
 * Covers the image features added to the Analyse flow: POST /analysis/images
 * (photo feedback) and POST /analysis/transcribe (screenshot import), plus the
 * two screens that drive them. Runs against the heuristic analyzers, so the
 * transcribe read deterministically returns the "nothing read" warning.
 */

test('photo feedback and screenshot import work end-to-end', async ({ context }) => {
  const account = makeAccount('analysis-media', 'user');
  const { page, token } = await signUpAndVerify(context, account);

  await test.step('POST /analysis/images stores the run and returns its detail', async () => {
    const res = await api<{
      id: string;
      images: { base64?: string }[];
      result: {
        model_version: string;
        images: { index: number; clarity_score: number; is_clear: boolean; feedback: string }[];
        overall: { summary: string; strengths: string[]; improvements: string[] };
      };
    }>('POST', '/analysis/images', {
      token,
      body: {
        images: [{ base64: PNG_BASE64, media_type: 'image/png' }],
        preferences: 'someone kind',
      },
    });
    expect(res.status).toBe(200);
    expect(res.body?.id).toMatch(/^[a-f0-9-]{36}$/);
    expect(res.body?.images[0]?.base64).toBe(PNG_BASE64);
    expect(res.body?.result.model_version).toContain('image-');
    expect(res.body?.result.images).toHaveLength(1);
    expect(res.body?.result.images[0]?.clarity_score).toBeGreaterThanOrEqual(0.6);
    expect(res.body?.result.images[0]?.is_clear).toBe(true);
    expect(res.body?.result.overall.summary).toContain('1 of 1');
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
