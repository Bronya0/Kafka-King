/*
 * Copyright 2025 Bronya0 <tangssst@163.com>.
 * Author Github: https://github.com/Bronya0
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     https://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package service

import (
	"app/backend/common"
	"app/backend/types"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
)

// ResetGroupOffsets 重置消费组的已提交 offset。
//
// strategy:
//   - "start":    每个分区重置到最早
//   - "end":      每个分区重置到最晚
//   - "timestamp": 重置到大于给定时间戳（毫秒）的第一条消息
//   - "absolute": 所有分区重置到 value 指定的同一 offset
//
// topics 为空时自动使用该 group 已提交过的所有 topic。
// 注意：若 group 仍有活跃成员，broker 会拒绝提交（需要先停止消费者）。
func (k *Service) ResetGroupOffsets(group string, topics []string, strategy string, value int64) *types.ResultResp {
	result := &types.ResultResp{}
	kac := k.adminClient()
	if kac == nil {
		result.Err = common.PleaseSelectErr
		return result
	}
	if group == "" {
		result.Err = "group is required"
		return result
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 未指定 topics：用该 group 已提交过的 offsets 推断 topic 列表
	if len(topics) == 0 {
		fetched, err := kac.FetchOffsets(ctx, group)
		if err != nil {
			result.Err = "FetchOffsets Error：" + err.Error()
			return result
		}
		seen := map[string]bool{}
		for _, o := range fetched.Sorted() {
			if o.Topic != "" && !seen[o.Topic] {
				seen[o.Topic] = true
				topics = append(topics, o.Topic)
			}
		}
		if len(topics) == 0 {
			result.Err = "no committed topics found for group " + group
			return result
		}
	}

	strategy = strings.ToLower(strategy)
	var (
		listed    kadm.ListedOffsets
		err       error
		operation string
	)
	switch strategy {
	case "start":
		operation = "ListStartOffsets"
		listed, err = kac.ListStartOffsets(ctx, topics...)
	case "end", "absolute":
		if strategy == "absolute" && value < 0 {
			result.Err = "offset must be >= 0"
			return result
		}
		operation = "ListEndOffsets"
		listed, err = kac.ListEndOffsets(ctx, topics...)
	case "timestamp":
		if value <= 0 {
			result.Err = "timestamp must be positive milliseconds"
			return result
		}
		operation = "ListOffsetsAfterMilli"
		listed, err = kac.ListOffsetsAfterMilli(ctx, value, topics...)
	default:
		result.Err = fmt.Sprintf("unsupported reset strategy: %s", strategy)
		return result
	}

	// Kafka 可能只报告分区级错误；先验证整批，再提交任何 offset。
	if err == nil {
		err = listed.Error()
	}
	if err != nil {
		result.Err = operation + " Error：" + err.Error()
		return result
	}
	target := kadm.Offsets{}
	for _, partitions := range listed {
		for _, l := range partitions {
			at, epoch := l.Offset, l.LeaderEpoch
			if strategy == "absolute" {
				at, epoch = value, -1
			}
			if at < 0 {
				result.Err = fmt.Sprintf("invalid offset for %s-%d: %d", l.Topic, l.Partition, at)
				return result
			}
			target.AddOffset(l.Topic, l.Partition, at, epoch)
		}
	}
	if len(target) == 0 {
		result.Err = "no partitions found for offset reset"
		return result
	}

	// 只断开当前集群中属于目标组的本地客户端，避免中断其他消费组。
	k.mutex.Lock()
	if k.kac != kac {
		k.mutex.Unlock()
		result.Err = "Kafka connection changed; retry the offset reset"
		return result
	}
	k.stopStreamsLocked(group)
	if k.oneShot != nil && k.oneShot.client != nil && k.oneShot.client.OptValue(kgo.ConsumerGroup) == group {
		k.oneShot.client.Close()
		k.oneShot = nil
	}
	k.mutex.Unlock()

	committed, err := kac.CommitOffsets(ctx, group, target)
	if err != nil {
		result.Err = "CommitOffsets Error：" + err.Error()
		return result
	}
	for _, c := range committed.Sorted() {
		if c.Err != nil {
			result.Err = fmt.Sprintf("commit %s-%d failed: %v", c.Topic, c.Partition, c.Err)
			return result
		}
	}

	// 返回重置后的 offset 便于前端回显
	offsets := make([]any, 0)
	for _, o := range target.Sorted() {
		offsets = append(offsets, map[string]any{
			"topic":     o.Topic,
			"partition": o.Partition,
			"at":        o.At,
		})
	}
	result.Result = map[string]any{"offsets": offsets}
	return result
}

// DeleteRecords 删除 topic 在给定 offset 之前的所有记录（不可恢复！）。
// partitions 为空表示所有分区；offset 为每个分区删除的上界（不含）。
// offset 传 -1 表示删除各分区的全部已存在消息（以 ListEndOffsets 为准）。
func (k *Service) DeleteRecords(topic string, partitions []int32, offset int64) *types.ResultResp {
	result := &types.ResultResp{}
	kac := k.adminClient()
	if kac == nil {
		result.Err = common.PleaseSelectErr
		return result
	}
	if topic == "" {
		result.Err = "topic is required"
		return result
	}
	if offset < -1 {
		result.Err = "offset must be -1 or >= 0"
		return result
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	ends, err := kac.ListEndOffsets(ctx, topic)
	if err == nil {
		err = ends.Error()
	}
	if err != nil {
		result.Err = "ListEndOffsets Error：" + err.Error()
		return result
	}
	if len(partitions) == 0 {
		for p := range ends[topic] {
			partitions = append(partitions, p)
		}
	}
	if len(partitions) == 0 {
		result.Err = fmt.Sprintf("no partitions found for topic %s", topic)
		return result
	}

	// 先检查所有目标分区；不要在报错前删除同一批中的有效分区。
	target := kadm.Offsets{}
	for _, p := range partitions {
		end, ok := ends.Lookup(topic, p)
		if !ok || p < 0 || end.Offset < 0 {
			result.Err = fmt.Sprintf("no valid end offset for %s-%d", topic, p)
			return result
		}
		at := offset
		if at == -1 {
			at = end.Offset // 只删除查询水位时已经存在的消息。
		} else if at > end.Offset {
			// 只有 -1 明确表示清空，不能把越界的显式 offset 静默当成清空。
			result.Err = fmt.Sprintf("delete offset %d exceeds end offset %d for %s-%d", offset, end.Offset, topic, p)
			return result
		}
		target.AddOffset(topic, p, at, -1)
	}

	resps, err := kac.DeleteRecords(ctx, target)
	if err != nil {
		result.Err = "DeleteRecords Error：" + err.Error()
		return result
	}
	deleted := make([]any, 0)
	resps.Each(func(r kadm.DeleteRecordsResponse) {
		if r.Err != nil {
			result.Err = fmt.Sprintf("delete %s-%d failed: %v", r.Topic, r.Partition, r.Err)
		}
		deleted = append(deleted, map[string]any{
			"topic":         r.Topic,
			"partition":     r.Partition,
			"low_watermark": r.LowWatermark, // 删除后的新起始 offset
		})
	})
	if result.Err != "" {
		return result
	}
	result.Result = map[string]any{"deleted": deleted}
	return result
}
