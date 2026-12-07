package controller

// reloadAlarmFunc is wired from the web layer to reschedule or cancel the
// CPU/memory alarm jobs after a settings save (the alarm thresholds live
// on the notification tabs). It replaces the old WeChat reload hook, which
// also carried the alarm rescheduling.
var reloadAlarmFunc func()

func SetReloadAlarmFunc(fn func()) { reloadAlarmFunc = fn }
