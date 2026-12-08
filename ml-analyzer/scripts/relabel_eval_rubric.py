"""Relabel eval conversations under docs/annotation_rubric.md.

Writes `*_rubric.jsonl` alongside the originals (originals untouched).
Each segment keeps its old label in `old_score` for divergence analysis.
Scores were produced by applying the rubric window-by-window:
mean of per-message receptions (silence=0, unreplied-final excluded,
empty window=0.5, match-carried moderated per the worked example).
"""

import json

HOLDOUT = {
    'holdout-001': [0.85, 0.85],
    'holdout-002': [0.15, 0.5],
    'holdout-003': [0.85],
    'holdout-004': [0.28, 0.0],
    'holdout-005': [0.5],
    'holdout-006': [0.85, 0.85],
    'holdout-007': [0.28],
    'holdout-008': [0.6, 0.6],
    'holdout-009': [0.0],
    'holdout-010': [0.72, 0.5],
    'holdout-011': [0.38, 0.15],
    'holdout-012': [0.85],
}

EXTENDED = {
    'ext-001': [0.72, 0.6, 0.28, 0.4, 0.4, 0.32, 0.4, 0.15, 0.15],
    'ext-002': [0.72, 0.85, 0.72, 0.85, 0.8, 0.92, 0.85, 0.72, 0.72, 0.5],
    'ext-003': [0.6, 0.72, 0.6, 0.33, 0.5, 0.8, 0.77, 0.92, 0.6, 0.5],
    'ext-004': [0.72, 0.72, 0.6, 0.85, 0.72, 0.6, 0.6, 0.6, 0.92, 0.8, 0.5],
    'ext-005': [0.72, 0.6, 0.6, 0.6, 0.72, 0.72, 0.85, 0.72, 0.8, 0.6],
    'ext-006': [0.6, 0.72, 0.6, 0.72, 0.6, 0.6, 0.6, 0.6, 0.8, 0.6],
    'ext-007': [0.6, 0.6, 0.6, 0.6, 0.6, 0.72, 0.6, 0.5, 0.6, 0.6],
    'ext-008': [0.6, 0.72, 0.6, 0.6, 0.72, 0.62, 0.6, 0.72, 0.72, 0.5],
    'ext-009': [0.6, 0.5, 0.6, 0.6, 0.6, 0.72, 0.6, 0.6, 0.72, 0.5],
    'ext-010': [0.6, 0.72, 0.85, 0.6, 0.6, 0.72, 0.6, 0.6, 0.85, 0.6],
    'ext-011': [0.6, 0.6, 0.6, 0.6, 0.72, 0.6, 0.72, 0.6, 0.6, 0.6],
    'ext-012': [0.5, 0.55, 0.5, 0.45, 0.45, 0.45, 0.55, 0.52, 0.62, 0.5, 0.5],
}


def relabel(src, dst, table):
    out = []
    with open(src) as f:
        for line in f:
            r = json.loads(line)
            segs = r.get('segments', [])
            new = table[r['conversation_id']]
            assert len(new) == len(segs), (
                f"{r['conversation_id']}: {len(new)} scores vs {len(segs)} segments"
            )
            r['old_segment_scores'] = [s.get('engagement_score') for s in segs]
            for s, sc in zip(segs, new):
                s['engagement_score'] = sc
            out.append(json.dumps(r))
    with open(dst, 'w') as f:
        f.write('\n'.join(out) + '\n')
    n_windows = sum(len(json.loads(l).get('segments', [])) for l in out)
    print(f'{dst}: {len(out)} conversations, {n_windows} windows')


if __name__ == '__main__':
    import os
    data = os.path.join(os.path.dirname(__file__), '..', 'data')
    relabel(os.path.join(data, 'eval_holdout.jsonl'),
            os.path.join(data, 'eval_holdout_rubric.jsonl'), HOLDOUT)
    relabel(os.path.join(data, 'eval_extended.jsonl'),
            os.path.join(data, 'eval_extended_rubric.jsonl'), EXTENDED)
