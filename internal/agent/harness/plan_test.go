package harness

import (
	"reflect"
	"testing"
	"time"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
)

func TestPlanWindowOf(t *testing.T) {
	for _, tt := range []struct {
		minutes int64
		want    v1alpha1.PlanWindow
		ok      bool
	}{{300, v1alpha1.PlanFiveHour, true}, {10080, v1alpha1.PlanSevenDay, true}, {60, "", false}, {0, "", false}} {
		if got, ok := PlanWindowOf(tt.minutes); got != tt.want || ok != tt.ok {
			t.Errorf("PlanWindowOf(%d) = %q, %v", tt.minutes, got, ok)
		}
	}
}

func TestMergePlanUsage(t *testing.T) {
	at := time.Date(2026, 10, 20, 8, 0, 0, 0, time.UTC)
	five := v1alpha1.PlanUsage{Window: v1alpha1.PlanFiveHour, First: 0.1, Last: 0.2, ResetsAt: at}
	week := v1alpha1.PlanUsage{Window: v1alpha1.PlanSevenDay, First: 0.3, Last: 0.4, ResetsAt: at}
	gwWeek := v1alpha1.PlanUsage{Window: v1alpha1.PlanSevenDay, First: 0.31, Last: 0.41, ResetsAt: at}
	tests := []struct {
		name       string
		base, over []v1alpha1.PlanUsage
		want       []v1alpha1.PlanUsage
	}{
		{"neither", nil, nil, nil},
		{"base only", []v1alpha1.PlanUsage{five}, nil, []v1alpha1.PlanUsage{five}},
		{"over only", nil, []v1alpha1.PlanUsage{week}, []v1alpha1.PlanUsage{week}},
		{"over replaces its window", []v1alpha1.PlanUsage{five, week}, []v1alpha1.PlanUsage{gwWeek}, []v1alpha1.PlanUsage{five, gwWeek}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MergePlanUsage(tt.base, tt.over); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("MergePlanUsage = %+v, want %+v", got, tt.want)
			}
		})
	}
}
