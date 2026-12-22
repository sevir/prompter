package main

import (
	"context"

	"github.com/sevir/prompter/internal/asr"
	"github.com/sevir/prompter/internal/model"
)

const (
	vadDir  = "silero-vad"
	vadFile = "silero_vad.onnx"
)

// modelStore describes the speech models. English has its own model because it makes fewer
// errors with a Spanish accent (docs/spikes/asr.md); the other one knows many languages.
func modelStore() (*model.Store, error) {
	dir, err := model.DefaultDir()
	if err != nil {
		return nil, err
	}
	return &model.Store{Dir: dir, Assets: assets}, nil
}

func recognizers(store *model.Store) func(context.Context, bool) (asr.Recognizer, error) {
	return func(_ context.Context, english bool) (asr.Recognizer, error) {
		o := asr.Options{Model: store.Path(englishDir, ""), VAD: store.Path(vadDir, vadFile)}
		if !english {
			o.Model, o.Multilingual = store.Path(multilingualDir, ""), true
		}
		return asr.Open(o)
	}
}
