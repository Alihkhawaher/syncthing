package app

import "github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
import (
	"fmt"
	"os/exec"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget/material"
)

var ignoreHelp = []string{
	"Lines are checked from the top, and the first line that matches decides. Put an exception above the line it makes an exception to.",
	"A line starting with / matches only at the top of this folder. Any other line matches in every folder inside it.",
	"* stands for any characters in a name, ** also across folders, ? for one character, [abc] for one of a, b or c.",
	"Exception (!): keep syncing what matches, even if a later line would ignore it. Exceptions make Syncthing look inside ignored folders, so scans take longer.",
	"Any case (?i): upper and lower case count as the same. On Windows they always do; this is for a list shared with other systems.",
	"May delete (?d): Syncthing may delete the match when it is all that stops a folder deleted on another device from being removed here.",
	"// starts a comment. #include <file> adds the lines of another file; it is kept exactly as it is.",
	"Ignoring something never deletes it, here or on other devices. After you save, Syncthing rescans the folder.",
}

// items are the parts of the ignore tab, for the editor's scrolling list.
func (e *ignoreEditor) items(u *UI) []layout.Widget {
	th := u.th
	items := []layout.Widget{
		func(gtx C) D { return e.intro(th, gtx) },
	}
	if e.unreadable {
		items = append(items, func(gtx C) D {
			return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return note(th, gtx, cRed, "Syncthing could not read this folder's ignore list, so it is not shown and can't be changed here (saving could lose lines). "+
							"Syncthing says: "+e.loadErr)
					}),
					rowGap(8),
					layout.Rigid(func(gtx C) D {
						return button(th, gtx, &e.openFile, btnGhost, "Open .stignore in Notepad", e.root != "")
					}),
				)
			})
		})
		return items
	}
	if e.loadErr != "" {
		items = append(items, func(gtx C) D {
			return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
				return note(th, gtx, cRed, "Syncthing can't use this list as it is: "+e.loadErr+". Fix the line marked in red (or the #include file it names), then save.")
			})
		})
	}
	if e.tg.show {
		if e.msg != "" {
			items = append(items, func(gtx C) D {
				return layout.Inset{Bottom: 8}.Layout(gtx, lbl(th, 13, e.msg, cAccent).Layout)
			})
		}
		return append(items, e.toggleItems(u)...)
	}
	items = append(items,
		func(gtx C) D { return e.addBar(th, gtx) },
	)
	if e.msg != "" {
		items = append(items, func(gtx C) D {
			col := cAccent
			if e.msgErr {
				col = cRed
			}
			return layout.Inset{Bottom: 8}.Layout(gtx, lbl(th, 13, e.msg, col).Layout)
		})
	}
	if e.textMode {
		items = append(items, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return boxFull(gtx, cBg, 8, 12, func(gtx C) D {
						gtx.Constraints.Min.Y = gtx.Dp(260)
						ed := material.Editor(th, &e.text, "One pattern per line")
						ed.Color, ed.HintColor, ed.Font.Typeface = cText, cFaint, monoFont
						return ed.Layout(gtx)
					})
				}),
				layout.Rigid(func(gtx C) D {
					probs := e.problems()
					if len(probs) == 0 {
						return layout.Inset{Top: 6}.Layout(gtx, lbl(th, 12, "The whole .stignore file, exactly as it will be saved. Switch back to List to see what each line does.", cFaint).Layout)
					}
					return layout.Inset{Top: 6}.Layout(gtx, lbl(th, 12, strings.Join(probs, "\n"), cRed).Layout)
				}),
			)
		})
		return items
	}
	vis := e.visible()
	if len(vis) == 0 {
		items = append(items, func(gtx C) D {
			return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D {
				return note(th, gtx, cMuted, "Nothing is ignored: everything in this folder is synced. Add a pattern above, or start from a ready-made list.")
			})
		})
	}
	esc := syncthing.EscapeCharOf(e.lines)
	probs := syncthing.ListProblems(e.lines)
	for k, i := range vis {
		k, i := k, i
		items = append(items, func(gtx C) D {
			if i >= len(e.lines) || i >= len(e.rows) {
				return D{}
			}
			return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D {
				return e.row(th, gtx, i, k, len(vis), esc, probs[i])
			})
		})
	}
	return items
}

func (e *ignoreEditor) introText() string {
	if e.tg.show {
		return "Switch on what you don't want synced. The files stay where they are; nothing is deleted. The other devices of this folder can use the same choice: open this page there and click Use them here too. If you switch something off again later, files that changed on both sides meanwhile show up as conflicts."
	}
	return "What matches a line below is not synced to or from this PC. It stays on disk; nothing is deleted. Lines are checked from the top: the first match decides."
}

func (e *ignoreEditor) intro(th *material.Theme, gtx C) D {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, lbl(th, 13, e.introText(), cMuted).Layout),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Rigid(func(gtx C) D {
					if e.tg.show {
						return D{}
					}
					t := "How it works"
					if e.showHelp {
						t = "Hide help"
					}
					return button(th, gtx, &e.helpBtn, btnSubtle, t, true)
				}),
				layout.Rigid(func(gtx C) D {
					if e.unreadable {
						return D{}
					}
					sel := 1
					if e.textMode {
						sel = 2
					}
					if e.tg.off {
						return tabBar(th, gtx, e.mode[1:], []string{"List", "Text"}, sel-1, nil)
					}
					if e.tg.show {
						sel = 0
					}
					return tabBar(th, gtx, e.mode[:], []string{"Toggles", "List", "Text"}, sel, nil)
				}),
			)
		}),
		layout.Rigid(func(gtx C) D {
			if !e.showHelp || e.tg.show {
				return D{}
			}
			return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
				return boxFull(gtx, cBg, 10, 12, func(gtx C) D {
					ch := make([]layout.FlexChild, 0, len(ignoreHelp))
					for _, s := range ignoreHelp {
						s := s
						ch = append(ch, layout.Rigid(func(gtx C) D {
							return layout.Inset{Bottom: 4}.Layout(gtx, lbl(th, 12, "•  "+s, cMuted).Layout)
						}))
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx, ch...)
				})
			})
		}),
		rowGap(12),
	)
}

func (e *ignoreEditor) addBar(th *material.Theme, gtx C) D {
	typed := strings.TrimSpace(e.addEd.Text())
	return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D {
		return boxFull(gtx, cCard, 10, 12, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx C) D {
							return textInput(th, gtx, &e.addEd, "Type a pattern, e.g. *.tmp, node_modules or /Archive", 0, true)
						}),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(func(gtx C) D { return button(th, gtx, &e.addBtn, btnPrimary, "Add", typed != "") }),
					)
				}),
				layout.Rigid(func(gtx C) D {
					if typed == "" {
						return layout.Inset{Top: 6}.Layout(gtx, lbl(th, 12, "Or pick what to ignore:", cFaint).Layout)
					}
					l := syncthing.ParseIgnoreLine(typed)
					if p := syncthing.LineProblem(l, syncthing.EscapeCharOf(e.effLines())); p != "" {
						return layout.Inset{Top: 6}.Layout(gtx, lbl(th, 12, p, cRed).Layout)
					}
					txt := syncthing.DescribeIgnoreLine(l)
					if notes := syncthing.IgnoreLineNotes(l); len(notes) > 0 {
						txt += " · " + strings.Join(notes, " · ")
					}
					return layout.Inset{Top: 6}.Layout(gtx, lbl(th, 12, "→ "+txt, cAccent).Layout)
				}),
				rowGap(8),
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return button(th, gtx, &e.pickFile, btnGhost, "Pick a file…", e.root != "") }),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(func(gtx C) D { return button(th, gtx, &e.pickFolder, btnGhost, "Pick a folder…", e.root != "") }),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(func(gtx C) D { return button(th, gtx, &e.presets, btnGhost, "Ready-made lists…", true) }),
					)
				}),
				rowGap(12),
				layout.Rigid(func(gtx C) D { return e.tester(th, gtx) }),
			)
		})
	})
}

func (e *ignoreEditor) tester(th *material.Theme, gtx C) D {
	p := strings.TrimSpace(e.testEd.Text())
	return layout.Inset{}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(lbl(th, 13, "Test a path:", cMuted).Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Rigid(func(gtx C) D {
				return textInput(th, gtx, &e.testEd, `e.g. Reports\2026\draft.tmp`, 300, true)
			}),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Flexed(1, func(gtx C) D {
				if p == "" {
					return D{}
				}
				ls, from := syncthing.ExpandShared(e.effLines(), e.tg.cur)
				i, ign := syncthing.MatchIgnore(ls, p)
				incl := ""
				for _, l := range ls {
					if l.Kind == syncthing.IgnInclude {
						incl = " (lines from #include files are not checked)"
					}
				}
				switch {
				case i < 0:
					return oneLine(lbl(th, 13, "✓ Synced: no line matches it"+incl, cGreen)).Layout(gtx)
				case ign && from[i] < 0:
					return oneLine(lbl(th, 13, "✕ Ignored by the toggle “"+e.tg.cur.ToggleOf(ls[i].Raw)+"”", cAmber)).Layout(gtx)
				case ign:
					return oneLine(lbl(th, 13, fmt.Sprintf("✕ Ignored by line %d: %s", from[i]+1, ls[i].Raw), cAmber)).Layout(gtx)
				}
				return oneLine(lbl(th, 13, fmt.Sprintf("✓ Synced: kept by the exception on line %d: %s", max(from[i], 0)+1, ls[i].Raw), cGreen)).Layout(gtx)
			}),
		)
	})
}

// row draws line i (k-th of n shown).
func (e *ignoreEditor) row(th *material.Theme, gtx C, i, k, n int, esc rune, problem string) D {
	l := e.lines[i]
	r := &e.rows[i]
	bg := cCard
	if problem != "" {
		bg = cDelBg
	}
	return boxFull(gtx, bg, 10, 0, func(gtx C) D {
		return layout.Inset{Left: 12, Right: 8, Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Dp(26)
					return lbl(th, 12, fmt.Sprint(i+1), cFaint).Layout(gtx)
				}),
				layout.Flexed(1, func(gtx C) D { return e.rowText(th, gtx, i, l, problem) }),
				layout.Rigid(func(gtx C) D {
					if !l.FlagsEditable() {
						return D{}
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return chip(th, gtx, &r.excl, "Exception", cGreen) }),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(func(gtx C) D { return chip(th, gtx, &r.fold, "Any case", cAccent) }),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(func(gtx C) D { return chip(th, gtx, &r.del, "May delete", cAmber) }),
						layout.Rigid(layout.Spacer{Width: 10}.Layout),
					)
				}),
				layout.Rigid(func(gtx C) D { return button(th, gtx, &r.up, btnSubtle, "↑", k > 0) }),
				layout.Rigid(func(gtx C) D { return button(th, gtx, &r.down, btnSubtle, "↓", k < n-1) }),
				layout.Rigid(func(gtx C) D { return button(th, gtx, &r.remove, btnSubtle, "Remove", true) }),
			)
		})
	})
}

func (e *ignoreEditor) rowText(th *material.Theme, gtx C, i int, l syncthing.IgnoreLine, problem string) D {
	switch l.Kind {
	case syncthing.IgnComment:
		l2 := lbl(th, 13, "// "+l.CommentText(), cFaint)
		l2.Font.Style = 1 // italic
		return l2.Layout(gtx)
	}
	desc := syncthing.DescribeIgnoreLine(l)
	col := cText
	if l.Exclude {
		col = cGreen
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return lbl(th, 14, desc, col).Layout(gtx) }),
		layout.Rigid(func(gtx C) D {
			raw := lbl(th, 12, l.Raw, cMuted)
			raw.Font.Typeface = monoFont
			notes := syncthing.IgnoreLineNotes(l)
			if l.Exclude {
				if j := syncthing.ShadowedBy(e.lines, i); j >= 0 {
					notes = append(notes, fmt.Sprintf("has no effect: line %d above already decides it; move this line above it", j+1))
				} else {
					notes = append(notes, "Syncthing looks inside ignored folders to find files to keep, so scans take longer")
				}
			}
			if l.Kind == syncthing.IgnPattern && !l.FlagsEditable() {
				notes = append(notes, "starts with ! or (?: change it in Text mode")
			}
			return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
				layout.Rigid(raw.Layout),
				layout.Rigid(func(gtx C) D {
					if len(notes) == 0 {
						return D{}
					}
					return layout.Inset{Left: 10}.Layout(gtx, lbl(th, 12, strings.Join(notes, " · "), cFaint).Layout)
				}),
			)
		}),
		layout.Rigid(func(gtx C) D {
			if problem == "" {
				return D{}
			}
			return lbl(th, 12, problem, tintText(cRed)).Layout(gtx)
		}),
	)
}

// dialogs draws the pick and preset dialogs; lay it out last.
func (e *ignoreEditor) dialogs(gtx C, th *material.Theme) {
	if e.pick.open {
		e.pickDialog(gtx, th)
	}
	if e.preset.open {
		e.presetDialog(gtx, th)
	}
}

func (e *ignoreEditor) pickDialog(gtx C, th *material.Theme) {
	pk := &e.pick
	esc := syncthing.EscapeCharOf(e.lines)
	name := pk.rel[strings.LastIndexAny(pk.rel, `\/`)+1:]
	ext := ""
	if i := strings.LastIndex(name, "."); i > 0 {
		ext = name[i:]
	}
	for c := range pk.choices {
		if pk.choices[c].Clicked(gtx) {
			pk.sel = syncthing.PickChoice(c)
		}
	}
	if pk.sel == syncthing.PickExt && (pk.dir || ext == "") {
		pk.sel = syncthing.PickExact
	}
	pat := syncthing.PatternForPick(pk.rel, pk.sel, esc)
	if pk.back.Clicked(gtx) {
		pk.open = false
	}
	if pk.ok.Clicked(gtx) {
		if e.addLine(pat) {
			pk.open = false
		} else {
			pk.open = false
		}
	}
	kind := "file"
	if pk.dir {
		kind = "folder"
	}
	pk.dlg.Layout(gtx, th, "Ignore “"+name+"”", 560, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(lbl(th, 13, "What should be ignored?", cMuted).Layout),
			rowGap(10),
			layout.Rigid(func(gtx C) D {
				return choiceRow(th, gtx, &pk.choices[syncthing.PickExact], pk.sel == syncthing.PickExact, true,
					"Only this "+kind, `\`+pk.rel)
			}),
			layout.Rigid(func(gtx C) D {
				return choiceRow(th, gtx, &pk.choices[syncthing.PickName], pk.sel == syncthing.PickName, true,
					"Anything named “"+name+"”", "In every folder inside this one")
			}),
			layout.Rigid(func(gtx C) D {
				sub := "In every folder inside this one"
				title := "Any file ending in “" + ext + "”"
				if pk.dir || ext == "" {
					title, sub = "Any file with the same extension", "This "+kind+" has no extension"
				}
				return choiceRow(th, gtx, &pk.choices[syncthing.PickExt], pk.sel == syncthing.PickExt, !pk.dir && ext != "", title, sub)
			}),
			rowGap(8),
			layout.Rigid(func(gtx C) D {
				raw := lbl(th, 13, "Pattern: "+pat, cText)
				raw.Font.Typeface = monoFont
				return raw.Layout(gtx)
			}),
			layout.Rigid(lbl(th, 12, syncthing.DescribeIgnoreLine(syncthing.ParseIgnoreLine(pat)), cAccent).Layout),
		)
	},
		func(gtx C) D { return button(th, gtx, &pk.back, btnGhost, "Cancel", true) },
		func(gtx C) D { return button(th, gtx, &pk.ok, btnPrimary, "Add to the list", true) },
	)
}

func (e *ignoreEditor) presetDialog(gtx C, th *material.Theme) {
	ps := &e.preset
	if ps.close.Clicked(gtx) {
		ps.open = false
		return
	}
	for i, p := range syncthing.IgnorePresets {
		if ps.add[i].Clicked(gtx) {
			var add []string
			for j, l := range p.Lines {
				if ps.checks[i][j].Value {
					add = append(add, l.Line)
				}
			}
			var n int
			e.lines, n = syncthing.AddIgnoreLines(e.lines, add)
			if n == 0 {
				e.setMsg("Nothing new to add from “"+p.Name+"”.", false)
			} else {
				e.setMsg(fmt.Sprintf("Added %d line(s) from “%s”. Save to apply.", n, p.Name), false)
			}
			ps.open = false
			return
		}
	}
	ps.list.Axis = layout.Vertical
	ps.dlg.Layout(gtx, th, "Ready-made lists", 680, func(gtx C) D {
		gtx.Constraints.Max.Y = gtx.Constraints.Max.Y - gtx.Dp(140)
		return ps.list.Layout(gtx, len(syncthing.IgnorePresets)+1, func(gtx C, i int) D {
			if i == 0 {
				return layout.Inset{Bottom: 10}.Layout(gtx, lbl(th, 13, "Tick the lines you want; lines already in the list are skipped. Each line is added at the end. “May delete” is on only for leftovers that are always safe to lose (caches, Office lock files): when their folder is deleted on another device, they are deleted here too instead of keeping it.", cMuted).Layout)
			}
			pi := i - 1
			p := syncthing.IgnorePresets[pi]
			return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D {
				return boxFull(gtx, cBg, 10, 12, func(gtx C) D {
					ch := []layout.FlexChild{
						layout.Rigid(func(gtx C) D {
							n := 0
							for j := range p.Lines {
								if ps.checks[pi][j].Value {
									n++
								}
							}
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx C) D {
									return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
										layout.Rigid(bold(lbl(th, 14, p.Name, cText)).Layout),
										layout.Rigid(lbl(th, 12, p.About, cMuted).Layout),
									)
								}),
								layout.Rigid(layout.Spacer{Width: 10}.Layout),
								layout.Rigid(func(gtx C) D {
									return button(th, gtx, &ps.add[pi], btnPrimary, fmt.Sprintf("Add %d", n), n > 0)
								}),
							)
						}),
						rowGap(6),
					}
					for j, l := range p.Lines {
						j, l := j, l
						ch = append(ch, layout.Rigid(func(gtx C) D {
							pl := syncthing.ParseIgnoreLine(l.Line)
							have := syncthing.HasIgnoreLine(e.lines, pl)
							sub := syncthing.DescribeIgnoreLine(pl)
							if have {
								sub = "already in the list"
								ps.checks[pi][j].Value = false
							} else if l.Note != "" {
								sub += " · careful: " + l.Note
							}
							g := gtx
							if have {
								g = gtx.Disabled()
							}
							return checkRow(th, g, &ps.checks[pi][j], l.Line, sub)
						}))
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx, ch...)
				})
			})
		})
	},
		func(gtx C) D { return button(th, gtx, &ps.close, btnGhost, "Close", true) },
	)
}

// hiddenCmdVisible runs a program with its window shown (Notepad).
func hiddenCmdVisible(name string, args ...string) error {
	return exec.Command(name, args...).Start()
}
