# ADR 0001 · One speech model per mode

Date: 2026-12-22. Status: accepted.

## Context

The analysis proposed Nemotron 3.5 for both modes, to download one model only. M0 compared it
with the English model on 3,140 words of English with a Spanish accent, which is how the
main user speaks: 14.4 % of errors against 10.3 %, in the same direction on every set.

## Decision

- English speech uses Nemotron Speech Streaming EN, 160 ms: continue mode, and translate mode
  when the source language is set to English.
- Everything else uses Nemotron 3.5, 560 ms.
- Only one model is in memory. Changing it takes one to two seconds.

## Consequences

- The first download is 940 MB instead of 475 MB, and 1.35 GB on disk.
- Better text where it matters most. To review with recordings of José's voice.
