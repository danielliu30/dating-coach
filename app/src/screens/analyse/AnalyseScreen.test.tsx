import { fireEvent, render, screen } from '@testing-library/react-native';
import React from 'react';

import AnalyseScreen from './AnalyseScreen';

jest.mock('../../api/client', () => ({
  api: {
    submitConversation: jest.fn(),
    transcribeChat: jest.fn(),
    analyzeImages: jest.fn(),
    coachProbe: jest.fn(),
  },
}));
jest.mock('expo-image-picker', () => ({ launchImageLibraryAsync: jest.fn() }));

const navigation = { navigate: jest.fn() } as unknown as React.ComponentProps<
  typeof AnalyseScreen
>['navigation'];
const props = { navigation, route: { key: 'Submit', name: 'Submit' } } as unknown as React.ComponentProps<
  typeof AnalyseScreen
>;

describe('AnalyseScreen', () => {
  it('shows the conversation panel by default and switches to photos', () => {
    render(<AnalyseScreen {...props} />);
    expect(screen.getByText('What do you want feedback on?')).toBeTruthy();
    expect(screen.getByPlaceholderText(/^me: your profile says you bake/)).toBeTruthy();

    fireEvent.press(screen.getByRole('radio', { name: 'Photos' }));
    expect(screen.getByText('Choose photos')).toBeTruthy();
    expect(screen.queryByPlaceholderText(/^me: your profile says you bake/)).toBeNull();

    fireEvent.press(screen.getByRole('radio', { name: 'Draft check' }));
    expect(screen.getByText('Check my draft')).toBeTruthy();

    fireEvent.press(screen.getByRole('radio', { name: 'Conversation' }));
    expect(screen.getByPlaceholderText(/^me: your profile says you bake/)).toBeTruthy();
  });

  it('keeps a half-written transcript when toggling modes', () => {
    render(<AnalyseScreen {...props} />);
    const input = screen.getByPlaceholderText(/^me: your profile says you bake/);
    fireEvent.changeText(input, 'me: half written');

    fireEvent.press(screen.getByRole('radio', { name: 'Photos' }));
    fireEvent.press(screen.getByRole('radio', { name: 'Conversation' }));

    expect(screen.getByPlaceholderText(/^me: your profile says you bake/).props.value).toBe('me: half written');
  });

  it('navigates to History from Past analyses', () => {
    render(<AnalyseScreen {...props} />);
    fireEvent.press(screen.getByText('Past analyses'));
    expect(navigation.navigate).toHaveBeenCalledWith('History');
  });
});
