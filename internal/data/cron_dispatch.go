package data

import (
	"context"
	"net/http"

	"go.kenn.io/kata/pkg/client"
	g "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/cronjobclient"
	"github.com/Dangerboi/tern-kata/internal/model"
)

// ExplainDispatch asks kata why the Native job cmd.JobUID does or does not dispatch. A daemon before kata v0.27 has no such route
// and is not asked. kata answers 404 for a job that is gone and 500 when it could not evaluate the job: neither is an error to
// show, the answer is just empty.
func (c *Client) ExplainDispatch(ctx context.Context, cmd model.LoadDispatch) (model.DispatchLoaded, error) {
	loaded := model.DispatchLoaded{Request: cmd.Request, JobUID: cmd.JobUID}
	if !c.atLeast(cronDeliveryFloor) {
		return loaded, nil
	}
	response, err := c.ExplainCronJobDispatchWithResponse(ctx, &g.ExplainCronJobDispatchRequestOptions{
		PathParams: &g.ExplainCronJobDispatchPath{ProjectID: cmd.ProjectID, CronUID: cmd.JobUID},
	})
	switch status := client.StatusCode(err); {
	case status == http.StatusNotFound || status == http.StatusInternalServerError:
		return loaded, nil
	case err != nil:
		return model.DispatchLoaded{}, daemonError(err)
	}
	dispatch := cronjobclient.Dispatch(*response.JSON200)
	loaded.Dispatch = &dispatch
	return loaded, nil
}
