package advice

import (
	"context"
	"errors"
	"fmt"

	"kuri/internal/scan"
)

// assessTree is shared by discovery and independent execution-time checks.
// Discovery passes the existing measurement. Only the count, never the
// ignored paths themselves, is included in the persistent advice item.
func assessTree(ctx context.Context, home string, i *Item, detail scan.Entry) (TreeReview, string, error) {
	i.TreeCheck, i.Ignored = "blocked", 0
	assess(ctx, i)
	if detail.Errors != 0 {
		i.Score, i.Risk, i.Reason = 0, "keep", "部分内容不可读，建议保留。"
	}
	if i.Risk != "review" {
		return TreeReview{}, "", errors.New(i.Reason)
	}
	review, main, err := treeMetadata(ctx, home, *i)
	if err != nil {
		i.Score, i.Risk, i.Reason = 0, "keep", err.Error()
		return TreeReview{}, "", err
	}
	i.Ignored = review.Count
	// Keep the original merge and age evidence, then explain what remains
	// for the single-tree confirmation dialog.
	switch {
	case review.Movable:
		i.TreeCheck = "ready"
		if review.Count == 0 {
			i.Reason += "未发现忽略项，移动前仍需单独确认。"
		} else {
			i.Reason += fmt.Sprintf("已识别 %d 个忽略项，移动前请逐项核对并单独确认。", review.Count)
		}
	case review.Count > len(review.Ignored):
		i.TreeCheck = "ignored"
		i.Reason += fmt.Sprintf("共 %d 个忽略项，超过预览上限，删除整树会移除全部忽略项。", review.Count)
	default:
		i.TreeCheck = "ignored"
		i.Reason += fmt.Sprintf("共 %d 个忽略项，部分无法确认可重建，删除整树会一并移除。", review.Count)
	}
	return review, main, nil
}
