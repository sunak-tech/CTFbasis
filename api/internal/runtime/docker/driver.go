package docker

import (
	"context"
	"errors"

	"github.com/docker/docker/client"
	"github.com/sunak-tech/CTFbasis/api/internal/runtime"
)

type Driver struct {
	client *client.Client
}

func New(cli *client.Client) *Driver {
	return &Driver{client: cli}
}

func (d *Driver) Spawn(ctx context.Context, req runtime.SpawnRequest) (*runtime.ConnectionInfo, error) {
	_ = ctx
	_ = req
	return nil, errors.New("docker runtime spawn not implemented")
}

func (d *Driver) Destroy(ctx context.Context, instanceID string) error {
	_ = ctx
	_ = instanceID
	return errors.New("docker runtime destroy not implemented")
}

func (d *Driver) Status(ctx context.Context, instanceID string) (*runtime.InstanceStatus, error) {
	_ = ctx
	_ = instanceID
	return nil, errors.New("docker runtime status not implemented")
}

func (d *Driver) Restart(ctx context.Context, instanceID string) error {
	_ = ctx
	_ = instanceID
	return errors.New("docker runtime restart not implemented")
}
