package web

import (
	"path/filepath"
	"testing"

	"github.com/robfig/cron/v3"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// The CPU/memory alarm samplers used to be scheduled by the WeChat reload
// hook; wave 1 removed the WeChat channel but kept the shared alarm
// scheduling (reloadAlarmJobs). This test is the old WeChat reload test
// re-pointed at the surviving SMTP channel.
func TestAlarmReloadSchedulesSamplersForEnabledNotifiers(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "pw-panel.db"))
	save := func(key, value string) {
		t.Helper()
		row := model.Setting{Key: key, Value: value}
		if err := database.GetDB().Where("key = ?", key).Assign(model.Setting{Value: value}).FirstOrCreate(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"tgBotEnable", "smtpEnable", "discordBotEnable"} {
		save(key, "false")
	}
	s := &Server{cron: cron.New()}
	s.reloadAlarmJobs()
	if got := len(s.cron.Entries()); got != 0 {
		t.Fatalf("disabled notifiers scheduled %d jobs, want zero", got)
	}
	save("smtpEnable", "true")
	save("smtpEnabledEvents", "cpu.high,memory.high")
	save("smtpCpu", "80")
	save("smtpMemory", "80")
	s.reloadAlarmJobs()
	if got := len(s.cron.Entries()); got != 2 || s.cpuAlarmEntryID == 0 || s.memoryAlarmEntryID == 0 {
		t.Fatalf("enabled SMTP alarms scheduled %d jobs, want CPU and memory samplers", got)
	}
	oldCPU := s.cpuAlarmEntryID
	save("pageSize", "50")
	s.reloadAlarmJobs()
	if s.cpuAlarmEntryID != oldCPU || len(s.cron.Entries()) != 2 {
		t.Fatal("unrelated settings save restarted the metric samplers")
	}
	save("smtpEnabledEvents", "cpu.high")
	s.reloadAlarmJobs()
	if len(s.cron.Entries()) != 1 || s.cpuAlarmEntryID != oldCPU || s.memoryAlarmEntryID != 0 {
		t.Fatal("dropping the memory event kept the memory sampler")
	}
	save("smtpEnable", "false")
	s.reloadAlarmJobs()
	if len(s.cron.Entries()) != 0 {
		t.Fatal("disabling the last notifier kept alarm samplers scheduled")
	}
}
