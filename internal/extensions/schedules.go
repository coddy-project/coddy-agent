package extensions

import "sort"

type ScheduleBinding struct {
	Entry    Entry
	Schedule ScheduleManifest
}

func ListSchedules(home string) []ScheduleBinding {
	entries, err := NewStore(home).List()
	if err != nil {
		return nil
	}
	var out []ScheduleBinding
	for _, entry := range entries {
		if !entry.Enabled || entry.API != 2 {
			continue
		}
		for _, schedule := range entry.Contributes.Schedules {
			out = append(out, ScheduleBinding{Entry: entry, Schedule: schedule})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		left := out[i].Entry.ID + "/" + out[i].Schedule.ID
		right := out[j].Entry.ID + "/" + out[j].Schedule.ID
		return left < right
	})
	return out
}
