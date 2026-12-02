import { expect, test } from '@playwright/test';

import { api } from '../helpers/api';
import { PNG, PNG_BASE64 } from '../helpers/png';
import { makeAccount, signUpAndVerify } from '../helpers/signUpAndVerify';
import { button } from '../helpers/ui';

/**
 * Covers the stored-analysis surfaces: GET …/messages (the transcript an
 * analysis scored), GET /analysis/images list + detail (stored photo runs),
 * and the history screen split into Conversations / Photo feedback with the
 * PhotoResult detail and the expandable transcript on the result screen.
 * Runs against the heuristic analyzers.
 */

test('stored analyses expose originals and list under their own sections', async ({ browser, context }) => {
  const { page, token } = await signUpAndVerify(context, makeAccount('analysis-history', 'user'));

  let conversationID = '';
  await test.step('submit a conversation and read its stored transcript back', async () => {
    const submitted = await api<{ id: string }>('POST', '/analysis/conversations', {
      token,
      body: {
        title: 'E2E transcript',
        platform: 'hinge',
        match_name: 'Sam',
        messages: [
          { sender: 'self', body: 'hey, how was your weekend?' },
          { sender: 'match', body: 'pretty good! yours?' },
        ],
      },
    });
    expect(submitted.status).toBe(202);

    const list = await api<{ conversations: { id: string; title: string }[] | null }>(
      'GET',
      '/analysis/conversations',
      { token },
    );
    conversationID = list.body?.conversations?.find((c) => c.title === 'E2E transcript')?.id ?? '';
    expect(conversationID).toMatch(/^[a-f0-9-]{36}$/);

    const messages = await api<{ messages: { sender: string; body: string; position: number }[] }>(
      'GET',
      `/analysis/conversations/${conversationID}/messages`,
      { token },
    );
    expect(messages.status).toBe(200);
    expect(messages.body?.messages.map((m) => m.body)).toEqual([
      'hey, how was your weekend?',
      'pretty good! yours?',
    ]);
    expect(messages.body?.messages.map((m) => m.sender)).toEqual(['self', 'match']);
  });

  await test.step('a photo analysis is stored and served by list and detail', async () => {
    const created = await api<{ id: string; result: { overall: { summary: string } } }>(
      'POST',
      '/analysis/images',
      { token, body: { images: [{ base64: PNG_BASE64, media_type: 'image/png' }] } },
    );
    expect(created.status).toBe(200);
    const imageAnalysisID = created.body?.id ?? '';
    expect(imageAnalysisID).toMatch(/^[a-f0-9-]{36}$/);
    expect(created.body?.result.overall.summary).toContain('1 of 1');

    const list = await api<{ analyses: { id: string; image_count: number; summary: string }[] }>(
      'GET',
      '/analysis/images',
      { token },
    );
    expect(list.status).toBe(200);
    expect(
      list.body?.analyses.some((a) => a.id === imageAnalysisID && a.image_count === 1 && a.summary.includes('1 of 1')),
    ).toBe(true);

    const detail = await api<{ images: { base64?: string }[]; result: { model_version: string } }>(
      'GET',
      `/analysis/images/${imageAnalysisID}`,
      { token },
    );
    expect(detail.status).toBe(200);
    expect(detail.body?.images[0]?.base64).toBe(PNG_BASE64);
    expect(detail.body?.result.model_version).toContain('image-');

    // Someone else's id is refused; a second account needs its own context
    // because the session lives in localStorage.
    const strangerCtx = await browser.newContext();
    try {
      const other = await signUpAndVerify(strangerCtx, makeAccount('analysis-history-other', 'user'));
      const forbidden = await api('GET', `/analysis/images/${imageAnalysisID}`, { token: other.token });
      expect(forbidden.status).toBe(403);
    } finally {
      await strangerCtx.close();
    }
  });

  await test.step('history splits text and image analyses into labelled sections', async () => {
    await page.goto('/analyse/history');
    await expect(page.getByText('Conversations')).toBeVisible();
    await expect(page.getByText('Photo feedback')).toBeVisible();
    await expect(page.getByText('E2E transcript')).toBeVisible();
    await expect(page.getByText(/1 of 1 inspected photos pass/)).toBeVisible();
  });

  await test.step('a photo row reopens the stored images and verdicts', async () => {
    await page.goto('/analyse/history');
    await page.getByText(/1 of 1 inspected photos pass/).click();
    await page.getByText('Your photos, reviewed').waitFor();
    await expect(page.getByText('The set')).toBeVisible();
    // The history screen stays mounted under PhotoResult, so the same summary
    // text resolves twice — keep only the visible (top) match.
    await expect(page.getByText(/1 of 1 inspected photos pass/).filter({ visible: true })).toBeVisible();
  });

  await test.step('the result screen expands to show the original transcript', async () => {
    await page.goto('/analyse/history');
    await page.getByText('E2E transcript').click();
    // The worker scores asynchronously; the result screen polls until it settles.
    await expect(page.getByText('Overall engagement')).toBeVisible({ timeout: 90_000 });

    await button(page, 'Original transcript').click();
    // Exact match: the analyzer's pattern text also quotes these messages.
    await expect(page.getByText('hey, how was your weekend?', { exact: true })).toBeVisible();
    await expect(page.getByText('pretty good! yours?', { exact: true })).toBeVisible();
  });
});
