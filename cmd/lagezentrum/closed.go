package main

import (
	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Нет доступа к архиву: база в архиве arkancrypt (так выбрано на экране
// первого входа), а папки базы нет — архив закрыт или с ним что-то ещё.
// Что именно, Lagezentrum не знает, поэтому только говорит об этом,
// коротко и без советов. Архив открыли — база появляется сама (base.go).

// lockedView — экран «нет доступа к архиву»: как экран первого входа
// (логотип, линия на том же месте), под линией — оранжевое «no access to
// archive», как и при выборе архива на экране первого входа.
func (m model) lockedView(st theme.Styles) string {
	w := max(min(m.width-2, SetupW), 20)
	msg := lipgloss.NewStyle().Foreground(st.Paused).Render(NoAccess)
	body := []string{"", lipgloss.PlaceHorizontal(m.width, lipgloss.Center, msg)}
	return m.logoFrame(st, st.FrameLine(w), body)
}
