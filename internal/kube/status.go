package kube

import (
	"slices"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/client-go/tools/cache"
)

// namespaceWatch is one namespace's informers and their last error.
type namespaceWatch struct {
	informers   []cache.SharedIndexInformer
	deployments cache.SharedIndexInformer
	// err and errAt are the last list or watch error; guarded by
	// Watcher.mu.
	err   string
	errAt time.Time
}

// WatchStatus is the runtime watch's state, for mybuilds doctor.
type WatchStatus struct {
	// Started is false until Run has created the informers.
	Started    bool              `json:"started"`
	SyncedAt   *time.Time        `json:"synced_at,omitempty"`
	Selector   string            `json:"selector"`
	Namespaces []NamespaceStatus `json:"namespaces"`
}

// NamespaceStatus is one watched namespace.
type NamespaceStatus struct {
	Namespace string `json:"namespace"`
	// Synced is true once every informer in the namespace has listed.
	Synced  bool       `json:"synced"`
	Error   string     `json:"error,omitempty"`
	ErrorAt *time.Time `json:"error_at,omitempty"`
}

// DeploymentInfo is what the watch sees of one Deployment.
type DeploymentInfo struct {
	// Found is true when the Deployment exists with the managed label.
	Found bool `json:"found"`
	// ReleaseID is its pod template's release-ID annotation.
	ReleaseID string `json:"release_id,omitempty"`
}

func (w *Watcher) watchError(nw *namespaceWatch, resource string, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	nw.err = resource + ": " + err.Error()
	nw.errAt = w.opts.Now().UTC()
}

// Status reports each watched namespace.
func (w *Watcher) Status() WatchStatus {
	st := WatchStatus{Selector: w.labels().Selector(), Namespaces: []NamespaceStatus{}}
	if t, ok := w.SyncedAt(); ok {
		st.SyncedAt = &t
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	st.Started = w.namespaces != nil
	for ns, nw := range w.namespaces {
		s := NamespaceStatus{Namespace: ns, Synced: true}
		for _, inf := range nw.informers {
			s.Synced = s.Synced && inf.HasSynced()
		}
		if nw.err != "" {
			t := nw.errAt
			s.Error, s.ErrorAt = nw.err, &t
		}
		st.Namespaces = append(st.Namespaces, s)
	}
	slices.SortFunc(st.Namespaces, func(a, b NamespaceStatus) int {
		if a.Namespace < b.Namespace {
			return -1
		}
		return 1
	})
	return st
}

// Deployment looks a Deployment up in the watch's cache, which holds only
// Deployments with the managed label.
func (w *Watcher) Deployment(namespace, name string) DeploymentInfo {
	w.mu.Lock()
	nw := w.namespaces[namespace]
	w.mu.Unlock()
	if nw == nil || nw.deployments == nil {
		return DeploymentInfo{}
	}
	obj, ok, err := nw.deployments.GetStore().GetByKey(namespace + "/" + name)
	if err != nil || !ok {
		return DeploymentInfo{}
	}
	d, ok := obj.(*appsv1.Deployment)
	if !ok {
		return DeploymentInfo{}
	}
	return DeploymentInfo{Found: true, ReleaseID: d.Spec.Template.Annotations[w.labels().ReleaseID]}
}
