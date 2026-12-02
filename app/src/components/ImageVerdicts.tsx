import React from 'react';
import { Image, StyleSheet, Text, View } from 'react-native';

import type { ImageAnalysisResult } from '../api/types';
import { SectionHeader } from './kit';
import { Badge, ScoreBar } from './ui';
import { colors, fonts, radii, shared, type } from '../theme';

const clearScore = (score: number) => `${Math.round(Math.max(0, Math.min(1, score)) * 100)}%`;

/**
 * The verdict half of a photo analysis: the set summary plus one card per
 * photo. `thumbs[i]` is an optional displayable uri for the photo at input
 * index i — the picker uri right after submitting, a stored data:/https uri
 * when reopening a saved analysis.
 */
export function ImageVerdicts({
  result,
  thumbs,
}: {
  result: ImageAnalysisResult;
  thumbs?: (string | null)[];
}): React.ReactElement {
  return (
    <View style={{ gap: 12 }}>
      <View style={shared.card}>
        <SectionHeader title="The set" caption={`model ${result.model_version}`} icon="albums-outline" hue="rose" />
        <Text style={type.body}>{result.overall.summary}</Text>
        {result.overall.strengths.length > 0 ? (
          <View style={{ gap: 4 }}>
            {result.overall.strengths.map((s) => (
              <Text key={s} style={type.caption}>· {s}</Text>
            ))}
          </View>
        ) : null}
        {result.overall.improvements.length > 0 ? (
          <View style={{ gap: 4 }}>
            {result.overall.improvements.map((s) => (
              <Text key={s} style={type.caption}>· {s}</Text>
            ))}
          </View>
        ) : null}
      </View>
      {result.images.map((img) => {
        const thumb = thumbs?.[img.index];
        return (
          <View key={img.index} style={shared.card}>
            {thumb ? <Image source={{ uri: thumb }} style={styles.thumb} resizeMode="cover" /> : null}
            <View style={styles.resultHeader}>
              <Text style={type.subheading}>Photo {img.index + 1}</Text>
              <View style={styles.badges}>
                {img.is_clear ? <Badge text="Clear" tone={colors.engaging} /> : <Badge text="Soft" tone={colors.neutral} />}
                {img.is_customer_focal_point ? (
                  <Badge text="You're the subject" tone={colors.sageDeep} />
                ) : (
                  <Badge text="Check the focus" tone={colors.neutral} />
                )}
              </View>
            </View>
            <View style={{ gap: 8 }}>
              <View style={styles.scoreRow}>
                <Text style={type.caption}>Clarity</Text>
                <ScoreBar score={img.clarity_score} />
                <Text style={styles.scoreValue}>{clearScore(img.clarity_score)}</Text>
              </View>
              <View style={styles.scoreRow}>
                <Text style={type.caption}>Focal point</Text>
                <ScoreBar score={img.subject_focus_score} />
                <Text style={styles.scoreValue}>{clearScore(img.subject_focus_score)}</Text>
              </View>
            </View>
            <Text style={type.body}>{img.feedback}</Text>
          </View>
        );
      })}
    </View>
  );
}

const styles = StyleSheet.create({
  thumb: {
    width: '100%',
    height: 180,
    borderRadius: radii.md,
    backgroundColor: colors.surfaceSunken,
  },
  resultHeader: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' },
  badges: { flexDirection: 'row', gap: 6, flexWrap: 'wrap' },
  scoreRow: { flexDirection: 'row', alignItems: 'center', gap: 10 },
  scoreValue: { fontFamily: fonts.sansBold, fontSize: 13, color: colors.text, minWidth: 34, textAlign: 'right' },
});
