package kube

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestLabelsUnderPrefix(t *testing.T) {
	if got := NewLabels(""); got != DefaultLabels || got.Selector() != DefaultLabelPrefix+"/managed=true" {
		t.Fatalf("NewLabels(\"\") = %+v", got)
	}
	l := NewLabels("delivery.example.org")
	if l.Managed != "delivery.example.org/managed" || l.ReleaseID != "delivery.example.org/release-id" ||
		l.Selector() != "delivery.example.org/managed=true" {
		t.Fatalf("NewLabels = %+v", l)
	}

	// The release ID is read from the configured annotation only.
	d := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "web", UID: "u"},
		Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{
			Annotations: map[string]string{l.ReleaseID: "web/abc1234/production/1", DefaultLabels.ReleaseID: "other"},
		}}},
	}
	ev, err := DeploymentEvent(d, l, false, at(1))
	if err != nil {
		t.Fatal(err)
	}
	if p := string(ev.Payload); !strings.Contains(p, `"web/abc1234/production/1"`) || strings.Contains(p, `"other"`) {
		t.Fatalf("payload = %s", ev.Payload)
	}
}
