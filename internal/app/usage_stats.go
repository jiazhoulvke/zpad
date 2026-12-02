package app

import (
	"log"

	"github.com/helloxz/zpad/internal/stats"
)

// StartStats starts the background reporter. It runs after the window is
// ready, and every failure stays inside the reporter: the editor must not
// notice that a report failed.
func (a *App) StartStats() {
	if a.usageStats != nil {
		return
	}
	defer func() {
		if v := recover(); v != nil {
			log.Printf("stats: start: %v", v)
			a.usageStats = nil
		}
	}()
	a.usageStats = stats.New(stats.Options{
		Dir:       a.SettingsDir,
		ProductID: stats.DefaultProduct,
		Version:   Version,
	})
	a.usageStats.Start(a.Settings.UsageStats)
}

// StopStats stops the reporter without waiting. It is called when the app
// returns from its run loop; a report in flight is canceled.
func (a *App) StopStats() {
	if a.usageStats != nil {
		a.usageStats.Close()
	}
}

// syncStats applies the settings switch. The reporter cancels an in-flight
// request when it is turned off.
func (a *App) syncStats() {
	if a.usageStats != nil {
		a.usageStats.SetEnabled(a.Settings.UsageStats)
	}
}
