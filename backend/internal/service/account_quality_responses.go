package service

import (
	"errors"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/accountquality"
)

// Some Responses providers put the answer in output_item.done and send an
// empty terminal output array. Others send only indexed deltas. Keep each
// message separate until its phase and the terminal status are known.
type qualityResponseOutput struct {
	active, unusable bool
	items            map[int]*qualityOutputItem
	size, lastIndex  int
}

type qualityOutputItem struct {
	phase string
	text  strings.Builder
}

func (o *qualityResponseOutput) observe(event map[string]any) error {
	kind := qualityString(event["type"])
	if !o.active && kind == "" && qualityString(event["status"]) == "completed" && event["output"] != nil {
		return o.observe(map[string]any{"type": "response.completed", "response": event})
	}
	switch kind {
	case "response.completed", "response.done":
		o.active = true
		final, ok := event["response"].(map[string]any)
		if !ok || final["error"] != nil || (qualityString(final["status"]) != "" && qualityString(final["status"]) != "completed") {
			o.unusable = true
			return nil
		}
		if output, _ := final["output"].([]any); len(output) > 0 {
			o.items, o.size, o.lastIndex = nil, 0, 0
			for i, raw := range output {
				item, _ := raw.(map[string]any)
				if err := o.update(i, item, true, ""); err != nil {
					return err
				}
			}
		}
	case "response.output_item.added", "response.output_item.done", "response.output_text.delta":
		o.active = true
		index := int(qualityNumber(event["output_index"]))
		item, _ := event["item"].(map[string]any)
		delta, _ := event["delta"].(string)
		return o.update(index, item, kind == "response.output_item.done", delta)
	}
	return nil
}

func (o *qualityResponseOutput) update(index int, raw map[string]any, done bool, delta string) error {
	if index < 0 || index >= 1024 {
		return errors.New("too many model output items")
	}
	if o.items == nil {
		o.items = make(map[int]*qualityOutputItem)
	}
	item := o.items[index]
	if item == nil {
		item = &qualityOutputItem{}
		o.items[index] = item
		o.lastIndex = max(o.lastIndex, index)
	}
	if raw != nil {
		kind := qualityString(raw["type"])
		if kind != "message" {
			item.phase = "ignore"
			if kind != "reasoning" {
				o.unusable = true
			}
			return nil
		}
		if phase := qualityString(raw["phase"]); phase != "" {
			item.phase = phase
		}
		if role := qualityString(raw["role"]); role != "" && role != "assistant" {
			item.phase = "ignore"
		}
		if status := qualityString(raw["status"]); status == "incomplete" || status == "failed" {
			o.unusable = true
		}
		if done {
			o.size -= item.text.Len()
			item.text.Reset()
			parts, _ := raw["content"].([]any)
			for _, rawPart := range parts {
				part, _ := rawPart.(map[string]any)
				switch qualityString(part["type"]) {
				case "output_text", "text":
					value, _ := part["text"].(string)
					if err := o.append(item, value); err != nil {
						return err
					}
				case "refusal":
					o.unusable = true
				}
			}
		}
	}
	return o.append(item, delta)
}

func (o *qualityResponseOutput) append(item *qualityOutputItem, value string) error {
	if item.phase != "" && item.phase != "final_answer" {
		return nil
	}
	if len(value) > accountquality.MaxOutputBytes-o.size {
		return errors.New("model output exceeds 8 MiB")
	}
	o.size += len(value)
	item.text.WriteString(value)
	return nil
}

func (o *qualityResponseOutput) answer() string {
	var final, unphased strings.Builder
	for i := 0; i <= o.lastIndex; i++ {
		if item := o.items[i]; item != nil {
			switch item.phase {
			case "final_answer":
				final.WriteString(item.text.String())
			case "":
				unphased.WriteString(item.text.String())
			}
		}
	}
	if final.Len() > 0 {
		return final.String()
	}
	return unphased.String()
}
