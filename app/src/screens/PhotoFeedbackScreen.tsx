import React from 'react';

import { IconDisc, PageHeader } from '../components/kit';
import { Screen } from '../components/ui';
import { PhotosPanel } from './analyse/PhotosPanel';

/**
 * Standalone /analyse/photos route: the same photo panel the unified Analyse
 * screen embeds, kept for deep links and the photo-feedback e2e flow.
 */
export default function PhotoFeedbackScreen(): React.ReactElement {
  return (
    <Screen>
      <PageHeader
        eyebrow="Photo feedback"
        title="Analyse your photos"
        subtitle="Pick profile photos and get a verdict on clarity and whether you are the clear subject."
        gradient="sunrise"
        aside={<IconDisc icon="images-outline" hue="sun" size={52} />}
      />
      <PhotosPanel />
    </Screen>
  );
}
