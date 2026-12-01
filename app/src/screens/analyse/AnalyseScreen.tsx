import type { NativeStackScreenProps } from '@react-navigation/native-stack';
import React, { useState } from 'react';
import { StyleSheet, View } from 'react-native';

import { IconDisc, PageHeader } from '../../components/kit';
import { Button, Chip, Screen } from '../../components/ui';
import type { AnalysisStackParams } from '../../navigation/types';
import { ConversationPanel } from './ConversationPanel';
import { PhotosPanel } from './PhotosPanel';
import { ProbePanel } from './ProbePanel';

type AnalyseMode = 'conversation' | 'photos' | 'check';

const MODES: { id: AnalyseMode; label: string }[] = [
  { id: 'conversation', label: 'Conversation' },
  { id: 'photos', label: 'Photos' },
  { id: 'check', label: 'Draft check' },
];

/**
 * The Analyse tab: one screen, one mode picker. Each mode is a dedicated
 * panel kept mounted while hidden, so toggling never loses a half-written
 * transcript or picked photos. New analysis types add a mode entry and a
 * panel rather than new cards on the page.
 */
export default function AnalyseScreen({
  navigation,
}: NativeStackScreenProps<AnalysisStackParams, 'Submit'>): React.ReactElement {
  const [mode, setMode] = useState<AnalyseMode>('conversation');

  return (
    <Screen>
      <PageHeader
        eyebrow="Analyse"
        title="What do you want feedback on?"
        subtitle="Pick a mode below — conversations get scored stretch by stretch, photos get a verdict, drafts get a pre-send check."
        gradient="sunrise"
        aside={<IconDisc icon="sparkles-outline" hue="sun" size={52} />}
      />
      <View style={styles.modes} accessibilityRole="radiogroup">
        {MODES.map((m) => (
          <Chip
            key={m.id}
            label={m.label}
            role="radio"
            selected={mode === m.id}
            onPress={() => setMode(m.id)}
          />
        ))}
      </View>
      <View style={mode === 'conversation' ? undefined : styles.hidden}>
        <ConversationPanel navigation={navigation} />
      </View>
      <View style={mode === 'photos' ? undefined : styles.hidden}>
        <PhotosPanel />
      </View>
      <View style={mode === 'check' ? undefined : styles.hidden}>
        <ProbePanel />
      </View>
      <Button
        label="Past analyses"
        icon="time-outline"
        variant="secondary"
        onPress={() => navigation.navigate('History')}
      />
    </Screen>
  );
}

const styles = StyleSheet.create({
  modes: { flexDirection: 'row', gap: 8 },
  hidden: { display: 'none' },
});
