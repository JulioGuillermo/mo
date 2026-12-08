package tui

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/charmbracelet/x/ansi"
)

// tone is how a kind of code looks: its colour, as #rrggbb, a ground of
// its own when it has one, and its weight.
type tone struct {
	color, background                      string
	bold, italic, underline, strikethrough bool
}

func (t tone) fg() color.Color {
	return lipgloss.Color(t.color)
}

// on is the tone as a style on a background, on the ground of its own when
// it has one.
func (t tone) on(background color.Color) lipgloss.Style {
	style := lipgloss.NewStyle().Background(background).Foreground(t.fg()).Bold(t.bold).Italic(t.italic).Underline(t.underline).Strikethrough(t.strikethrough)
	if t.background != "" {
		style = style.Background(col(t.background))
	}
	return style
}

// syntaxColors are the tones of code by what each piece is; program,
// shortFlag, longFlag and path are of the commands of the shell, and mark
// of the ! before one typed.
type syntaxColors struct {
	text, keyword, builtin, str, comment, operator, punctuation, variable, number tone
	function, typ, constant, attribute                                            tone
	program, shortFlag, longFlag, path, mark                                      tone
	// markdown are the tones of markdown's pieces, made from the look of the
	// screen when the palette is; the themes leave it empty.
	markdown markdownColors
}

// markdownColors are how the pieces of markdown look in a file's view, as
// the rendered view shows them: the first heading on the accent when the
// look has a heading colour, the rest and the words of links bold, strong
// bold, emph italic, struck text crossed, code on a ground of its own and
// link addresses underlined.
type markdownColors struct {
	title, heading, strong, emph, strike, code, linkText, link tone
}

// markdownTones are markdown's pieces in a look, dark or light, on the text
// of a theme of code colours: a heading takes the look's heading colour
// when it has one, else the theme's text's, the first the look's text on
// its accent when the look has a heading, and code the look's inline
// code's.
func markdownTones(colors syntaxColors, dark bool) markdownColors {
	look := ui(dark)
	heading := look.heading
	if heading == "" {
		heading = colors.text.color
	}
	title := tone{color: heading, bold: true}
	if look.heading != "" {
		title = tone{color: look.onAccent, background: look.accent, bold: true}
	}
	return markdownColors{
		title:    title,
		heading:  tone{color: heading, bold: true},
		strong:   tone{color: colors.text.color, bold: true},
		emph:     tone{color: colors.text.color, italic: true},
		strike:   tone{color: colors.text.color, strikethrough: true},
		code:     tone{color: look.inlineCode, background: look.inlineCodeBack},
		linkText: tone{color: heading, bold: true},
		link:     tone{color: look.cyan, underline: true},
	}
}

// of is the tone of a kind of markdown, when the kind is one markdown tells
// apart.
func (m markdownColors) of(kind chroma.TokenType) (tone, bool) {
	switch kind {
	case chroma.GenericHeading:
		return m.title, true
	case chroma.GenericSubheading:
		return m.heading, true
	case chroma.GenericStrong:
		return m.strong, true
	case chroma.GenericEmph:
		return m.emph, true
	case chroma.GenericDeleted:
		return m.strike, true
	case chroma.LiteralStringBacktick:
		return m.code, true
	case chroma.NameTag:
		return m.linkText, true
	case chroma.NameAttribute:
		return m.link, true
	}
	return tone{}, false
}

// Kinds of the pieces of a shell command chroma has no name for.
const (
	kindProgram chroma.TokenType = 900000 + iota
	kindShortFlag
	kindLongFlag
	kindPath
)

func syntaxPalette(dark bool) syntaxColors {
	colors := currentSyntax().colors(dark)
	colors.markdown = markdownTones(colors, dark)
	return colors
}

func (c syntaxColors) of(language string, kind chroma.TokenType) tone {
	if language == "markdown" {
		if piece, ok := c.markdown.of(kind); ok {
			return piece
		}
	}
	switch {
	case kind == kindProgram:
		return c.program
	case kind == kindShortFlag:
		return c.shortFlag
	case kind == kindLongFlag:
		return c.longFlag
	case kind == kindPath:
		return c.path
	case kind.InCategory(chroma.Comment):
		return c.comment
	case kind == chroma.KeywordType:
		return c.typ
	case kind == chroma.KeywordConstant:
		return c.constant
	case kind.InCategory(chroma.Keyword):
		return c.keyword
	case kind == chroma.NameBuiltin || kind == chroma.NameBuiltinPseudo:
		return c.builtin
	case kind == chroma.NameFunction || kind == chroma.NameFunctionMagic:
		return c.function
	case kind == chroma.NameClass || kind == chroma.NameNamespace || kind == chroma.NameException:
		return c.typ
	case kind == chroma.NameConstant:
		return c.constant
	case kind == chroma.NameAttribute || kind == chroma.NameTag || kind == chroma.NameDecorator || kind == chroma.NameProperty:
		return c.attribute
	case kind == chroma.NameVariable || kind.InSubCategory(chroma.NameVariable) || kind == chroma.LiteralStringInterpol:
		return c.variable
	case kind.InSubCategory(chroma.LiteralString):
		return c.str
	case kind.InSubCategory(chroma.LiteralNumber):
		return c.number
	case kind.InCategory(chroma.Operator):
		return c.operator
	case kind.InCategory(chroma.Punctuation):
		return c.punctuation
	}
	return c.text
}

// highlightLines colours code of a language and wraps it to width, every
// piece on background so the block stays whole; a language chroma does not
// know is plain text.
func highlightLines(code, language string, width int, background color.Color, dark bool) []string {
	return highlightWith(syntaxPalette(dark), code, language, width, background)
}

func highlightWith(colors syntaxColors, code, language string, width int, background color.Color) []string {
	code = strings.ReplaceAll(strings.TrimRight(ansi.Strip(code), "\n"), "\t", "    ")
	tokens := []chroma.Token{{Type: chroma.Text, Value: code}}
	dialect, isShell := shellDialectFor(language)
	switch {
	case isShell:
		tokens = dialect.tokens(code)
	case language != "":
		if lexer := lexers.Get(language); lexer != nil {
			if iterator, err := chroma.Coalesce(lexer).Tokenise(nil, code); err == nil {
				tokens = iterator.Tokens()
			}
		}
	}
	width = max(width, 10)
	var lines []string
	var line strings.Builder
	used := 0
	for _, token := range tokens {
		style := colors.of(language, token.Type).on(background)
		var piece strings.Builder
		flush := func() {
			if piece.Len() > 0 {
				line.WriteString(style.Render(piece.String()))
				piece.Reset()
			}
		}
		for _, character := range token.Value {
			if character == '\n' || used == width {
				flush()
				lines = append(lines, line.String())
				line.Reset()
				used = 0
				if character == '\n' {
					continue
				}
			}
			piece.WriteRune(character)
			used += max(ansi.StringWidth(string(character)), 1)
		}
		flush()
	}
	lines = append(lines, line.String())
	if len(lines) > 1 && ansi.Strip(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}
