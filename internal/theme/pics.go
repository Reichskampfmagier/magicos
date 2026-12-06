package theme

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Pics — картинки у терминала (Unicode placeholders kitty, ImageVirtual):
// у каждой разной картинки свой номер, передаётся она один раз, а в кадре
// её номер появляется только после того, как она ушла в терминал
// (Delivered). До того видна прежняя. Заменять картинку под тем же
// номером нельзя: kitty не перерисовывает под заполнителями то, что уже
// нарисовано.
//
// Общее для всех копий модели (Bubble Tea копирует модель по значению),
// поэтому — указатель.
type Pics struct {
	ids     map[string]uint32 // ключ картинки → номер
	next    uint32
	sent    map[uint32]bool // уже у терминала
	pending map[uint32]bool // рисуется или в пути
	shown   uint32          // последняя показанная; 0 — ни одной
}

// NewPics — картинки с номерами от first.
func NewPics(first uint32) *Pics {
	return &Pics{ids: map[string]uint32{}, next: first, sent: map[uint32]bool{}, pending: map[uint32]bool{}}
}

// PicSpec — одна картинка: ключ, место в знаках и как её нарисовать (PNG).
type PicSpec struct {
	Key        string
	Cols, Rows int
	Draw       func() []byte
}

// ID — номер картинки с ключом key (новый ключ получает новый номер).
func (p *Pics) ID(key string) uint32 {
	id, ok := p.ids[key]
	if !ok {
		id = p.next
		p.next++
		p.ids[key] = id
	}
	return id
}

// Sent — у терминала ли уже картинка key.
func (p *Pics) Sent(key string) bool { return p.sent[p.ID(key)] }

// View — номер для кадра: нужной картинки, если она уже у терминала,
// иначе прежней; 0 — показать ещё нечего.
func (p *Pics) View(key string) uint32 {
	if id := p.ID(key); p.sent[id] {
		p.shown = id
	}
	return p.shown
}

// Shown — последняя показанная картинка; 0 — ни одной.
func (p *Pics) Shown() uint32 { return p.shown }

// Reset — забыть, какая картинка показана: следующий показ — не прежняя.
func (p *Pics) Reset() { p.shown = 0 }

// picPayload — картинки для терминала. Печатает их Bubble Tea (tea.Raw),
// потом то же сообщение приходит в Update — значит, они уже в выводе.
type picPayload struct {
	owner *Pics
	ids   []uint32
	data  string
}

func (p picPayload) String() string { return p.data }

// Sync — передать терминалу те из want, которых у него ещё нет; nil — всё
// уже там или в пути. Рисует и сжимает в фоне.
func (p *Pics) Sync(want []PicSpec) tea.Cmd {
	todo := map[uint32]PicSpec{}
	for _, w := range want {
		if id := p.ID(w.Key); !p.sent[id] && !p.pending[id] {
			p.pending[id] = true
			todo[id] = w
		}
	}
	if len(todo) == 0 {
		return nil
	}
	return func() tea.Msg {
		pl := picPayload{owner: p}
		var b strings.Builder
		for id, w := range todo {
			b.WriteString(ImageVirtual(id, w.Cols, w.Rows, w.Draw()))
			pl.ids = append(pl.ids, id)
		}
		pl.data = b.String()
		return tea.Raw(pl)()
	}
}

// Delivered — сообщение tea.Raw дошло до Update: если это наши картинки,
// они уже у терминала. Утилита зовёт его на каждый tea.RawMsg.
func (p *Pics) Delivered(msg tea.RawMsg) {
	pl, ok := msg.Msg.(picPayload)
	if !ok || pl.owner != p {
		return
	}
	for _, id := range pl.ids {
		p.sent[id], p.pending[id] = true, false
	}
}

// Drop — убрать из терминала картинки с ключами keys (больше не нужны:
// кадры анимации). Возвращает команды терминалу (tea.Raw).
func (p *Pics) Drop(keys []string) string {
	var b strings.Builder
	for _, k := range keys {
		id, ok := p.ids[k]
		if !ok {
			continue
		}
		b.WriteString(DeleteImage(id))
		delete(p.ids, k)
		delete(p.sent, id)
		delete(p.pending, id)
		if p.shown == id {
			p.shown = 0
		}
	}
	return b.String()
}

// Forget — убрать все картинки из терминала (при выходе).
func (p *Pics) Forget() string {
	var b strings.Builder
	for _, id := range p.ids {
		b.WriteString(DeleteImage(id))
	}
	return b.String()
}
