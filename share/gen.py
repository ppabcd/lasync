import html, glob, os
os.chdir(os.path.join(os.path.dirname(os.path.abspath(__file__)), '..'))
files = ['go.mod'] + ['main.go'] + sorted(f for f in glob.glob('*.go') if f != 'main.go')
blocks, nav = [], []
for i, f in enumerate(files):
    src = open(f).read()
    blocks.append(f'<section id="f{i}"><div class="blk"><div class="h"><span>{html.escape(f)}</span><button data-t="c{i}">Copy</button></div><pre><code id="c{i}">{html.escape(src)}</code></pre></div></section>')
    nav.append(f'<a href="#f{i}">{html.escape(f)}</a>')
tpl = open('share/template.html').read()
page = tpl.replace('{{COUNT}}', str(len(files))).replace('{{NAV}}', ''.join(nav)).replace('{{FILES}}', ''.join(blocks))
open('share/index.html', 'w').write(page)
print(len(files), 'files,', len(page), 'bytes')
