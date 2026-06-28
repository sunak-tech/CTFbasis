package k8s

import (
	"context"
	"errors"

	"github.com/sunak-tech/CTFbasis/api/internal/runtime"
	"k8s.io/client-go/kubernetes"
)

type Driver struct {
	client kubernetes.Interface
}

func New(clientset kubernetes.Interface) *Driver {
	return &Driver{client: clientset}
}

func (d *Driver) Spawn(ctx context.Context, req runtime.SpawnRequest) (*runtime.ConnectionInfo, error) {
	_ = ctx
	_ = req
	return nil, errors.New("kubernetes runtime spawn not implemented")
}

func (d *Driver) Destroy(ctx context.Context, instanceID string) error {
	_ = ctx
	_ = instanceID
	return errors.New("kubernetes runtime destroy not implemented")
}

func (d *Driver) Status(ctx context.Context, instanceID string) (*runtime.InstanceStatus, error) {
	_ = ctx
	_ = instanceID
	return nil, errors.New("kubernetes runtime status not implemented")
}

func (d *Driver) Restart(ctx context.Context, instanceID string) error {
	_ = ctx
	_ = instanceID
	return errors.New("kubernetes runtime restart not implemented")
}
