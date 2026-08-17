package store

import (
	"github.com/hualong/patrol-server/internal/domain"
)

// cloneTask returns a deep copy of a PatrolTask so callers cannot mutate
// stored state through a returned pointer.
func cloneTask(t *domain.PatrolTask) *domain.PatrolTask {
	if t == nil {
		return nil
	}
	cp := *t
	if t.RangerIDs != nil {
		cp.RangerIDs = append([]string(nil), t.RangerIDs...)
	}
	return &cp
}

// cloneEquipment returns a copy of an Equipment.
func cloneEquipment(e *domain.Equipment) *domain.Equipment {
	if e == nil {
		return nil
	}
	cp := *e
	return &cp
}

// cloneIssue returns a deep copy of an EquipmentIssue.
func cloneIssue(i *domain.EquipmentIssue) *domain.EquipmentIssue {
	if i == nil {
		return nil
	}
	cp := *i
	if i.RequestedTypes != nil {
		cp.RequestedTypes = append([]domain.EquipmentType(nil), i.RequestedTypes...)
	}
	if i.ItemIDs != nil {
		cp.ItemIDs = append([]string(nil), i.ItemIDs...)
	}
	return &cp
}

// cloneAnomaly returns a copy of an Anomaly.
func cloneAnomaly(a *domain.Anomaly) *domain.Anomaly {
	if a == nil {
		return nil
	}
	cp := *a
	return &cp
}

// cloneAttendance returns a copy of an Attendance.
func cloneAttendance(a *domain.Attendance) *domain.Attendance {
	if a == nil {
		return nil
	}
	cp := *a
	return &cp
}

// cloneTrackPoint returns a copy of a TrackPoint.
func cloneTrackPoint(p *domain.TrackPoint) *domain.TrackPoint {
	if p == nil {
		return nil
	}
	cp := *p
	return &cp
}
