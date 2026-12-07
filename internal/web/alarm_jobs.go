package web

import "github.com/tooti4270/pw-panel/v3/internal/web/job"

// reloadAlarmJobs reconciles the CPU/memory alarm jobs with the current
// notification settings. It used to also schedule the WeChat report job;
// the WeChat channel surface was removed in wave 1, so only the shared
// alarm scheduling remains here.
func (s *Server) reloadAlarmJobs() {
	s.alarmScheduleMu.Lock()
	defer s.alarmScheduleMu.Unlock()
	if s.cron == nil {
		return
	}
	if s.alarmScheduler != s.cron {
		s.alarmScheduler = s.cron
		s.cpuAlarmEntryID, s.memoryAlarmEntryID = 0, 0
	}
	if s.cpuAlarmWanted() {
		if s.cpuAlarmEntryID == 0 {
			s.cpuAlarmEntryID, _ = s.cron.AddJob(cadenceCPUAlarm, job.NewCheckCpuJob())
		}
	} else if s.cpuAlarmEntryID != 0 {
		s.cron.Remove(s.cpuAlarmEntryID)
		s.cpuAlarmEntryID = 0
	}
	if s.memoryAlarmWanted() {
		if s.memoryAlarmEntryID == 0 {
			s.memoryAlarmEntryID, _ = s.cron.AddJob(cadenceMemoryAlarm, job.NewCheckMemJob())
		}
	} else if s.memoryAlarmEntryID != 0 {
		s.cron.Remove(s.memoryAlarmEntryID)
		s.memoryAlarmEntryID = 0
	}
}
