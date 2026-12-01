import { fireEvent, render, screen } from '@testing-library/react-native';
import React from 'react';

import { GoalField } from './GoalField';

const PRESETS = ['Get to a first date', 'Keep the conversation going'];

describe('GoalField', () => {
  it('fills the goal when a preset chip is pressed', () => {
    const onChangeText = jest.fn();
    render(<GoalField label="Goal" value="" onChangeText={onChangeText} presets={PRESETS} />);

    fireEvent.press(screen.getByRole('radio', { name: 'Get to a first date' }));
    expect(onChangeText).toHaveBeenCalledWith('Get to a first date');
  });

  it('clears the goal when the active preset is pressed again', () => {
    const onChangeText = jest.fn();
    render(
      <GoalField label="Goal" value="Get to a first date" onChangeText={onChangeText} presets={PRESETS} />,
    );

    fireEvent.press(screen.getByRole('radio', { name: 'Get to a first date' }));
    expect(onChangeText).toHaveBeenCalledWith('');
  });

  it('marks only the matching preset as selected', () => {
    render(<GoalField label="Goal" value="Keep the conversation going" onChangeText={jest.fn()} presets={PRESETS} />);

    expect(screen.getByRole('radio', { name: 'Keep the conversation going' }).props.accessibilityState.checked).toBe(true);
    expect(screen.getByRole('radio', { name: 'Get to a first date' }).props.accessibilityState.checked).toBe(false);
  });

  it('hides the chip row when no presets are given', () => {
    render(<GoalField label="Goal" value="custom" onChangeText={jest.fn()} />);

    expect(screen.queryByRole('radio')).toBeNull();
    expect(screen.getByDisplayValue('custom')).toBeTruthy();
  });
});
