import React, { useState } from 'react';
import { StyleSheet, Text, View } from 'react-native';

import { api } from '../../api/client';
import type { CoachingProbe } from '../../api/types';
import { GoalField } from '../../components/GoalField';
import { SectionHeader } from '../../components/kit';
import { Badge, Button, Field } from '../../components/ui';
import { PROBE_GOAL_PRESETS } from '../../lib/analysisGoals';
import { colors, shared, type } from '../../theme';

const KIND_LABELS: Record<CoachingProbe['kind'], string> = {
  'before-you-send': 'Pause',
  'want-check': 'Your goal',
  'pattern-probe': 'Pattern',
  'feeling-surface': 'Feeling',
};

/**
 * Draft-check panel: an unsent message plus an optional goal goes to
 * POST /analysis/probe, which answers with open questions to sit with —
 * never a rewrite. Ephemeral by contract: results are not stored.
 */
export function ProbePanel(): React.ReactElement {
  const [draft, setDraft] = useState('');
  const [goal, setGoal] = useState('');
  const [probes, setProbes] = useState<CoachingProbe[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const check = async () => {
    if (!draft.trim()) {
      setError('Write your draft first.');
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const out = await api.coachProbe({ draft: draft.trim(), goal: goal.trim() || undefined });
      setProbes(out.probes);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'could not check the draft');
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <View style={shared.card}>
        <SectionHeader
          title="Your draft"
          caption="The message you are about to send. We probe it, we never rewrite it."
          icon="chatbox-ellipses-outline"
          hue="sky"
        />
        <Field
          label="Draft message"
          value={draft}
          onChangeText={(text) => {
            setDraft(text);
            setProbes(null);
          }}
          multiline
          placeholder="want to grab drinks friday?"
        />
        <GoalField
          label="Your goal (optional)"
          hint="What should this conversation achieve?"
          value={goal}
          onChangeText={(text) => {
            setGoal(text);
            setProbes(null);
          }}
          presets={PROBE_GOAL_PRESETS}
        />
        {error ? <Text style={shared.error}>{error}</Text> : null}
        <Button label="Check my draft" icon="sparkles-outline" onPress={check} loading={busy} />
      </View>
      {probes !== null ? (
        <View style={shared.card}>
          <SectionHeader
            title="Before you send"
            caption="Open questions to sit with — the draft stays yours."
            icon="help-buoy-outline"
            hue="rose"
          />
          {probes.length === 0 ? (
            <Text style={type.body}>Nothing worth pausing on — send it.</Text>
          ) : (
            probes.map((probe, i) => (
              <View key={`${probe.kind}-${i}`} style={styles.probe}>
                <Badge text={KIND_LABELS[probe.kind] ?? probe.kind} tone={colors.sageDeep} />
                <Text style={type.body}>{probe.text}</Text>
              </View>
            ))
          )}
        </View>
      ) : null}
    </>
  );
}

const styles = StyleSheet.create({
  probe: { gap: 6, paddingVertical: 8, borderTopWidth: StyleSheet.hairlineWidth, borderTopColor: colors.border },
});
