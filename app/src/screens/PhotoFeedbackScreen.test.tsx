import { fireEvent, render, screen, waitFor } from '@testing-library/react-native';
import * as ImagePicker from 'expo-image-picker';
import React from 'react';

import { api } from '../api/client';
import PhotoFeedbackScreen from './PhotoFeedbackScreen';

jest.mock('../api/client', () => ({ api: { analyzeImages: jest.fn() } }));
jest.mock('expo-image-picker', () => ({ launchImageLibraryAsync: jest.fn() }));

const mockedApi = api as jest.Mocked<typeof api>;
const mockedPicker = ImagePicker.launchImageLibraryAsync as jest.Mock;
const navigation = { navigate: jest.fn() };
const props = { navigation, route: { key: 'Photos', name: 'Photos' } } as unknown as React.ComponentProps<
  typeof PhotoFeedbackScreen
>;

const asset = (over: Record<string, unknown> = {}) => ({
  uri: 'file:///photo1.jpg',
  base64: 'aGVsbG8=',
  mimeType: 'image/jpeg',
  fileName: 'photo1.jpg',
  width: 100,
  height: 100,
  ...over,
});

const verdict = {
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
};

// POST /analysis/images returns the stored detail; the screen reads .result.
const result = {
  id: 'ia1',
  created_at: '2030-01-01T00:00:00Z',
  preferences: '',
  model_version: 'img-v1',
  images: [{ base64: 'aGVsbG8=', media_type: 'image/jpeg' as const }],
  result: verdict,
};

describe('PhotoFeedbackScreen', () => {
  beforeEach(() => jest.clearAllMocks());

  it('refuses to submit with no photos', () => {
    render(<PhotoFeedbackScreen {...props} />);
    fireEvent.press(screen.getByText('Get feedback'));
    expect(screen.getByText('Choose at least one photo first.')).toBeTruthy();
    expect(mockedApi.analyzeImages).not.toHaveBeenCalled();
  });

  it('keeps picked photos out of the request until submit and renders the verdict', async () => {
    mockedPicker.mockResolvedValue({ canceled: false, assets: [asset()] });
    mockedApi.analyzeImages.mockResolvedValue(result);
    render(<PhotoFeedbackScreen {...props} />);

    fireEvent.press(screen.getByText('Choose photos'));
    await screen.findByLabelText('Remove photo 1');
    expect(screen.getByText('1')).toBeTruthy();

    fireEvent.press(screen.getByText('Get feedback'));
    await screen.findByText('A solid set.');
    expect(mockedApi.analyzeImages).toHaveBeenCalledWith({
      images: [{ base64: 'aGVsbG8=', media_type: 'image/jpeg' }],
      preferences: undefined,
    });
    expect(screen.getByText('Sharp and well lit; you are clearly the subject.')).toBeTruthy();
    expect(screen.getByText('80%')).toBeTruthy();
    expect(screen.getByText('60%')).toBeTruthy();
    expect(screen.getByText("You're the subject")).toBeTruthy();
  });

  it('skips assets without base64 and caps at 10 photos', async () => {
    const many = Array.from({ length: 12 }, (_, i) => asset({ uri: `file:///p${i}.png`, fileName: `p${i}.png`, mimeType: 'image/png' }));
    many.push(asset({ uri: 'file:///nob64.png', base64: null, fileName: 'nob64.png' }));
    mockedPicker.mockResolvedValue({ canceled: false, assets: many });
    render(<PhotoFeedbackScreen {...props} />);

    fireEvent.press(screen.getByText('Choose photos'));
    await screen.findByLabelText('Remove photo 10');
    expect(screen.queryByLabelText('Remove photo 11')).toBeNull();
    expect(screen.getByText(/10-photo limit/)).toBeTruthy();
  });

  it('shows the API error when analysis fails', async () => {
    mockedPicker.mockResolvedValue({ canceled: false, assets: [asset()] });
    mockedApi.analyzeImages.mockRejectedValue(new Error('analyzer down'));
    render(<PhotoFeedbackScreen {...props} />);

    fireEvent.press(screen.getByText('Choose photos'));
    await screen.findByLabelText('Remove photo 1');
    fireEvent.press(screen.getByText('Get feedback'));
    await screen.findByText('analyzer down');
  });
});
