# Tokenizer logo kit generator: writes every SVG in svg/ from the geometry below
# and the outlined wordmark in wordmark.json. Run: python3 tokenizer-mark.py
import json, os
os.chdir(os.path.dirname(os.path.abspath(__file__)))

# [T] on a grid of 9 x 7 cells, U units each, at (OX, OY) in a 256 box.
# Multiples of 8 so that at 32px every edge lands on a whole pixel.
U, OX, OY = 24, 16, 40
CELLS = ["##.....##", "#.......#", "#.#####.#", "#...#...#", "#...#...#", "#...#...#", "##..#..##"]
# The hero letters' ┐│┘ line: the outline moved half a cell right and down,
# kept only where it does not run under a cell. One stray corner inside the
# right bracket is left out on purpose.
SHADOW = [
    [(2, .5), (2.5, .5), (2.5, 1.5), (1.5, 1.5), (1.5, 6)],
    [(2, 6.5), (2.5, 6.5), (2.5, 7.5), (.5, 7.5), (.5, 7)],
    [(7, 2.5), (7.5, 2.5), (7.5, 3.5), (5.5, 3.5), (5.5, 7.5), (4.5, 7.5), (4.5, 7)],
    [(4, 3.5), (2.5, 3.5), (2.5, 3)],
    [(9, .5), (9.5, .5), (9.5, 7.5), (7.5, 7.5), (7.5, 7)],
]
INK_DARK, INK_LIGHT, PAPER_DARK, PAPER_LIGHT = "#ecebe5", "#1a1915", "#0f0f0e", "#f5f3ec"
f = lambda v: f"{v:g}"

def cells():
    d = []
    for r, row in enumerate(CELLS):
        c = 0
        while c < len(row):
            if row[c] == "#":
                s = c
                while c < len(row) and row[c] == "#": c += 1
                x, y = OX + s * U, OY + r * U
                d.append(f"M{f(x)} {f(y)}H{f(x + (c - s) * U)}V{f(y + U)}H{f(x)}Z")
            else: c += 1
    return "".join(d)

def shadow(t):
    d, h = [], t / 2
    for line in SHADOW:
        for (x1, y1), (x2, y2) in zip(line, line[1:]):
            X1, Y1, X2, Y2 = OX + x1 * U, OY + y1 * U, OX + x2 * U, OY + y2 * U
            d.append(f"M{f(min(X1, X2) - h)} {f(min(Y1, Y2) - h)}H{f(max(X1, X2) + h)}V{f(max(Y1, Y2) + h)}H{f(min(X1, X2) - h)}Z")
    return "".join(d)

C, S4, S8 = cells(), shadow(4), shadow(8)
W = json.load(open("wordmark.json"))
MARK = f'<path d="{C}"/><path d="{S4}"/>'

def svg(name, w, h, body, fill, bg=None, title="Tokenizer"):
    rect = f'<rect width="{f(w)}" height="{f(h)}" fill="{bg}"/>' if bg else ""
    open(f"svg/{name}.svg", "w").write(
        f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {f(w)} {f(h)}" width="{f(w)}" height="{f(h)}" role="img" aria-labelledby="t">'
        f'<title id="t">{title}</title>{rect}<g fill="{fill}">{body}</g></svg>\n')

# Symbol, in the three cuts and four colours.
for suffix, fill in (("", "#000000"), ("-white", "#ffffff"), ("-ink-dark", INK_DARK), ("-ink-light", INK_LIGHT)):
    svg(f"tokenizer-mark{suffix}", 256, 256, MARK, fill)
svg("tokenizer-mark-small", 256, 256, f'<path d="{C}"/><path d="{S8}"/>', "#000000")
svg("tokenizer-mark-16", 256, 256, f'<path d="{C}"/>', "#000000")

# Horizontal lockup: wordmark cap height = the T inside the brackets, baseline on its foot.
hw = 304 + W["horizontal"]["width"] + 16
for suffix, fill in (("", "#000000"), ("-white", "#ffffff"), ("-ink-dark", INK_DARK), ("-ink-light", INK_LIGHT)):
    svg(f"tokenizer-lockup{suffix}", round(hw), 256, MARK + f'<path d="{W["horizontal"]["d"]}"/>', fill)

# Stacked lockup: symbol centred over a wordmark with cap height 96.
sw = W["stacked"]["width"] + 32
mx = sw / 2 - (OX + 9 * U / 2 + U / 4)
stack = f'<g transform="translate({f(round(mx, 2))} 0)">{MARK}</g><path transform="translate(16 384)" d="{W["stacked"]["d"]}"/>'
for suffix, fill in (("", "#000000"), ("-white", "#ffffff")):
    svg(f"tokenizer-lockup-stacked{suffix}", round(sw), 416, stack, fill)

# Favicon (also public/favicon.svg) and app-icon master: ink on dark paper.
svg("tokenizer-favicon", 256, 256, f'<path transform="translate(26 26) scale(0.82)" d="{C}"/>', INK_DARK, PAPER_DARK)
svg("tokenizer-app-icon", 256, 256, f'<g transform="translate(36.4 36.4) scale(0.72)"><path d="{C}"/><path d="{S8}"/></g>', INK_DARK, PAPER_DARK)
print("wrote", len(os.listdir("svg")), "files to svg/")
