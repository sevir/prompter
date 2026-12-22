package main

import (
	"github.com/sevir/prompter/internal/asr"
	"github.com/sevir/prompter/internal/model"
)

const (
	englishDir      = "sherpa-onnx-nemotron-speech-streaming-en-0.6b-160ms-int8-2026-04-25"
	multilingualDir = "sherpa-onnx-nemotron-3.5-asr-streaming-0.6b-560ms-int8-2026-06-11"

	releases = "https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/"
)

// Sizes and checksums are from docs/spikes/asr.md.
var assets = []model.Asset{
	{
		Dir: englishDir, URL: releases + englishDir + ".tar.bz2", Files: asr.ModelFiles,
		SHA256: "0ae73a41cd51599dc7cac9ac083d9d35de53d762ca45923505fde47a3751814b", Size: 463945198, Unpacked: 662_700_000,
		Sizes: map[string]int64{"encoder.int8.onnx": 652916849, "decoder.int8.onnx": 7257753, "joiner.int8.onnx": 1735862, "tokens.txt": 8952},
	},
	{
		Dir: multilingualDir, URL: releases + multilingualDir + ".tar.bz2", Files: asr.ModelFiles,
		SHA256: "c6bf5e0df765f9d5b43bc9e0536d4b4b3e7d40bdf5ecf13e45f134c51c05ae3a", Size: 475271763, Unpacked: 684_600_000,
		Sizes: map[string]int64{"encoder.int8.onnx": 657601403, "decoder.int8.onnx": 14978075, "joiner.int8.onnx": 9504438, "tokens.txt": 131440},
	},
	{
		Dir: vadDir, URL: releases + vadFile, Files: []string{vadFile},
		SHA256: "9e2449e1087496d8d4caba907f23e0bd3f78d91fa552479bb9c23ac09cbb1fd6", Size: 643854, Unpacked: 643854,
		Sizes: map[string]int64{vadFile: 643854},
	},
}
