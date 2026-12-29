package sandbox

import (
	"context"
	"time"

	ateapi "go.ate.dev/substrate/api/ateapi/v1"
)

// Size is what a sandbox may use of a worker: CPU in thousandths of a core, and
// Memory in bytes.
type Size struct{ CPU, Memory int64 }

// AsLarge reports whether the size is at least the other in both, so that no
// worker without room for the other has room for it.
func (s Size) AsLarge(other Size) bool { return s.CPU >= other.CPU && s.Memory >= other.Memory }

// Size returns the size of the harness's new sandboxes.
func (h Harness) Size() Size {
	return Size{CPU: h.Resources.Limits.Cpu().MilliValue(), Memory: h.Resources.Limits.Memory().Value()}
}

// Room is room on a worker.
type Room struct{ Sandboxes, CPU, Memory int64 }

// Plus returns both rooms together.
func (r Room) Plus(other Room) Room {
	return Room{r.Sandboxes + other.Sandboxes, r.CPU + other.CPU, r.Memory + other.Memory}
}

// Less returns what is left of the room without the other, which can be less
// than nothing.
func (r Room) Less(other Room) Room {
	return Room{r.Sandboxes - other.Sandboxes, r.CPU - other.CPU, r.Memory - other.Memory}
}

// Holds reports whether the other room fits in this one.
func (r Room) Holds(other Room) bool {
	return r.Sandboxes >= other.Sandboxes && r.CPU >= other.CPU && r.Memory >= other.Memory
}

// Worker is a worker that takes sandboxes.
type Worker struct {
	// Name is that of its pod.
	Name string
	// Total is the worker's room, and Free what its sandboxes leave of it.
	Total, Free Room
	overhead    *ateapi.RuntimeOverhead
}

// Takes returns the room that a sandbox of the size takes on the worker, where
// its runtime needs memory of its own.
func (w Worker) Takes(size Size) Room {
	// Substrate charges a fixed overhead plus a rate per GiB, which is at most
	// one GiB. Split before multiplying.
	const gib = 1 << 30
	rate := w.overhead.GetMemoryBytesPerGib()
	runtime := w.overhead.GetMemoryBytes() + size.Memory/gib*rate + (size.Memory%gib)*rate/gib
	return Room{Sandboxes: 1, CPU: size.CPU, Memory: size.Memory + runtime}
}

// Workers returns the workers that take sandboxes, with what is free on them now.
func (c *Client) Workers(ctx context.Context) ([]Worker, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var workers []Worker
	var page string
	for {
		listed, err := c.control.ListWorkers(ctx, &ateapi.ListWorkersRequest{Options: &ateapi.ListOptions{PageSize: pageSize, PageToken: page}})
		if err != nil {
			return nil, err
		}
		for _, each := range listed.GetWorkers() {
			if c.takesSandboxes(each) {
				workers = append(workers, workerOf(each))
			}
		}
		if page = listed.GetNextPageToken(); page == "" {
			return workers, nil
		}
	}
}

func (c *Client) takesSandboxes(worker *ateapi.Worker) bool {
	status := worker.GetStatus()
	for key, value := range c.settings.Pool {
		if label, ok := worker.GetLabels()[key]; !ok || label != value {
			return false
		}
	}
	classes := status.GetSandboxClasses()
	return status.GetState() == ateapi.WorkerState_WORKER_STATE_ACTIVE && status.GetRegisteredEpoch() != 0 &&
		len(classes) > 0 && classes[0].GetSandboxClass() != ""
}

func workerOf(worker *ateapi.Worker) Worker {
	status := worker.GetStatus()
	capacity, used := status.GetCapacity(), status.GetAllocated()
	w := Worker{
		Name:     worker.GetWorkerPod(),
		Total:    Room{int64(capacity.GetActors()), capacity.GetCpuMillicores(), capacity.GetMemoryBytes()},
		overhead: status.GetSandboxClasses()[0].GetDefaultRuntime().GetActorOverhead(),
	}
	w.Free = w.Total.Less(Room{int64(used.GetActors()), used.GetCpuMillicores(), used.GetMemoryBytes()})
	return w
}
