package ui

func (a *App) anyActiveRun() bool { return a.home.runningCount() > 0 }
