import React from 'react';
import { StyleSheet, Text, View } from 'react-native';

import { type } from '../theme';
import { Chip, Field } from './ui';

/**
 * Optional free-text goal shared by the photo and message-check analyses.
 * Preset chips fill the field (tapping the active chip clears it); whatever
 * ends up in the box is sent verbatim, so presets never become a separate
 * code path.
 */
export function GoalField({
  value,
  onChangeText,
  presets = [],
  label,
  placeholder,
  hint,
}: {
  value: string;
  onChangeText: (text: string) => void;
  presets?: string[];
  label: string;
  placeholder?: string;
  hint?: string;
}): React.ReactElement {
  return (
    <View style={styles.wrap}>
      {presets.length > 0 ? (
        <View style={styles.chips}>
          {presets.map((preset) => (
            <Chip
              key={preset}
              label={preset}
              role="radio"
              selected={value === preset}
              onPress={() => onChangeText(value === preset ? '' : preset)}
            />
          ))}
        </View>
      ) : null}
      <Field label={label} value={value} onChangeText={onChangeText} placeholder={placeholder} />
      {hint ? <Text style={type.caption}>{hint}</Text> : null}
    </View>
  );
}

const styles = StyleSheet.create({
  wrap: { gap: 10 },
  chips: { flexDirection: 'row', flexWrap: 'wrap', gap: 8 },
});
