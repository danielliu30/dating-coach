import { render, screen } from '@testing-library/react-native';
import React from 'react';

import { api } from '../api/client';
import PhotoResultScreen from './PhotoResultScreen';

jest.mock('@react-navigation/native', () => {
  const React = require('react');
  return { useFocusEffect: (effect: () => void) => React.useEffect(effect, [effect]) };
});

jest.mock('../api/client', () => ({ api: { imageAnalysis: jest.fn() } }));

const mocked = api as jest.Mocked<typeof api>;
const props = {
  navigation: { navigate: jest.fn() },
  route: { key: 'PhotoResult', name: 'PhotoResult', params: { imageAnalysisID: 'ia1' } },
} as unknown as React.ComponentProps<typeof PhotoResultScreen>;

const detail = {
  id: 'ia1',
  created_at: '2030-01-01T00:00:00Z',
  preferences: 'someone kind',
  model_version: 'img-v1',
  images: [{ base64: 'aGVsbG8=', media_type: 'image/jpeg' as const }],
  result: {
    model_version: 'img-v1',
    images: [
      {
        index: 0,
        clarity_score: 0.8,
        is_clear: true,
        subject_focus_score: 0.6,
        is_customer_focal_point: true,
        feedback: 'Sharp and well lit; you are clearly the subject.',
      },
    ],
    overall: { summary: 'A solid set.', strengths: ['Good light'], improvements: ['Crop tighter'] },
  },
};

describe('PhotoResultScreen', () => {
  beforeEach(() => jest.clearAllMocks());

  it('loads the stored analysis and renders its verdicts', async () => {
    mocked.imageAnalysis.mockResolvedValue(detail);
    render(<PhotoResultScreen {...props} />);

    await screen.findByText('A solid set.');
    expect(mocked.imageAnalysis).toHaveBeenCalledWith('ia1');
    expect(screen.getByText('someone kind')).toBeTruthy();
    expect(screen.getByText('Sharp and well lit; you are clearly the subject.')).toBeTruthy();
    expect(screen.getByText('80%')).toBeTruthy();
  });

  it('shows a retryable error when the analysis cannot be loaded', async () => {
    mocked.imageAnalysis.mockRejectedValue(new Error('gone'));
    render(<PhotoResultScreen {...props} />);

    await screen.findByText('Couldn’t load this photo analysis');
    expect(screen.getByText('gone')).toBeTruthy();
    expect(screen.getByText('Try again')).toBeTruthy();
  });
});
