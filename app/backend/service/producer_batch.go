package service

import (
	"context"

	"github.com/twmb/franz-go/pkg/kgo"
)

const produceBatchSize = 1000

// produceRepeated bounds the number of outstanding records regardless of the
// requested count. All batches share the caller's deadline. On error, report
// confirmed acknowledgements only; an unacknowledged write may still have landed.
func produceRepeated(ctx context.Context, produce func(context.Context, ...*kgo.Record) kgo.ProduceResults, template kgo.Record, count int) (int, error) {
	acknowledged := 0
	for remaining := count; remaining > 0; {
		if err := ctx.Err(); err != nil {
			return acknowledged, err
		}
		size := min(remaining, produceBatchSize)
		batch := make([]kgo.Record, size)
		records := make([]*kgo.Record, size)
		for i := range batch {
			batch[i] = template
			records[i] = &batch[i]
		}
		results := produce(ctx, records...)
		for _, result := range results {
			if result.Err == nil {
				acknowledged++
			}
		}
		if err := results.FirstErr(); err != nil {
			return acknowledged, err
		}
		remaining -= size
	}
	return acknowledged, nil
}
