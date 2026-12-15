package gui

import (
	"context"
	"errors"

	"kuri/internal/provider"
)

var errNoRoute = errors.New("unknown API route")

func (a *app) get(path string) (any, error) {
	switch path {
	case "/api/state":
		return a.state(), nil
	case "/api/recovery":
		return a.recovery(), nil
	case "/api/providers":
		return provider.Presets(), nil
	case "/api/provider/preferences":
		return a.preferences(), nil
	default:
		return nil, errNoRoute
	}
}

// Keep the local API surface in one place. Commands with no response body
// return nil and the HTTP layer supplies the standard acknowledgement.
func (a *app) post(ctx context.Context, path string, q request) (any, error) {
	switch path {
	case "/api/scan":
		if q.Confirm == "full" {
			a.watch.Reset()
		}
		if !a.startScan() {
			return nil, errors.New("当前操作尚未完成")
		}
		return nil, nil
	case "/api/stop":
		a.stopScan()
		return nil, nil
	case "/api/map":
		return a.mapState(q.Path, q.Confirm == "refresh")
	case "/api/docker":
		return nil, a.dockerRefresh(ctx)
	case "/api/reveal":
		if q.Confirm == "recovery" {
			return nil, a.revealRecovery(q)
		}
		return nil, a.reveal(q)

	case "/api/provider/preferences":
		return nil, a.savePreferences(q)
	case "/api/provider/models":
		return listModels(ctx, q)
	case "/api/provider/test":
		return nil, a.testProvider(ctx, q)
	case "/api/analyze":
		return a.analyzeTarget(ctx, q)
	case "/api/review", "/api/summarize":
		if q.Provider == "" {
			return nil, errors.New("请先选择 API 服务")
		}
		if path == "/api/review" {
			return a.review(ctx, q)
		}
		return nil, a.startCloud(q.Config, q.Key, provider.NewClient())

	case "/api/organize":
		return a.organize(q.Confirm == "refresh"), nil
	case "/api/organize/group":
		return a.openGroup(q.ID)
	case "/api/organize/move", "/api/organize/manual":
		return a.moveTemp(ctx, q, path == "/api/organize/manual")
	case "/api/organize/insight":
		return a.groupInsight(ctx, q)
	case "/api/organize/analyze":
		return a.analyzeTemp(ctx, q)
	case "/api/organize/preview":
		return a.previewTemp(ctx, q)
	case "/api/organize/reveal":
		return nil, a.revealMember(q)

	case "/api/auto/plan":
		return a.prepareReview(ctx)
	case "/api/auto/assess":
		return a.assessNext(ctx, q, provider.NewClient())
	case "/api/auto/delete":
		return a.rescanAfter(a.moveAuto(ctx, q))
	case "/api/force/plan":
		return a.previewForce(ctx, q)
	case "/api/force/delete":
		return a.rescanAfter(a.forceDelete(ctx, q))
	case "/api/auto/status", "/api/organize/status", "/api/artifacts/status":
		return a.artifactProgress(q.Confirm, false)
	case "/api/auto/stop", "/api/organize/stop", "/api/artifacts/stop":
		return a.artifactProgress(q.Confirm, true)

	case "/api/manual/check":
		return a.previewManual(ctx, q.ID)
	case "/api/manual/move":
		return a.rescanAfter(nil, a.moveManual(ctx, q))
	case "/api/trash":
		return a.trash(ctx, q)
	case "/api/restore":
		return nil, a.restore(q.ID)
	case "/api/tree/check":
		return a.previewTree(ctx, q.ID)
	case "/api/tree/move":
		return nil, a.archiveTree(ctx, q)
	case "/api/artifacts/check":
		return a.previewArtifacts(ctx, q.ID)
	case "/api/artifacts/move":
		result, err := a.moveArtifacts(ctx, q)
		// Even a partial move invalidates the worktree's inventory.
		if result.Moved > 0 {
			a.startScan()
		}
		return result, err
	default:
		return nil, errNoRoute
	}
}

func (a *app) rescanAfter(out any, err error) (any, error) {
	if err == nil {
		a.startScan()
	}
	return out, err
}
