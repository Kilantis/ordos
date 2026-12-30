import os
import unittest

import support
from confluence_markdown import escape, to_markdown

SAMPLES = os.path.join(support.TESTS, "samples")
CLOUD = "https://example.atlassian.net/wiki"
DATACENTER = "https://wiki.example.net/confluence"


def convert(body, base_url=CLOUD, heading_offset=0):
    return to_markdown(body, base_url, heading_offset)


class SampleTests(unittest.TestCase):
    """Bodies shaped as each edition returns them, against their expected Markdown.

    The samples are synthetic: their markup follows what Confluence Cloud and
    Confluence Data Center write, their content is invented.
    """

    def test_samples(self):
        names = sorted(name[:-5] for name in os.listdir(SAMPLES) if name.endswith(".html"))
        self.assertEqual(names, ["cloud-export-view", "cloud-storage", "datacenter-export-view", "datacenter-storage"])
        for name in names:
            with self.subTest(sample=name):
                with open(os.path.join(SAMPLES, name + ".html"), encoding="utf-8") as file:
                    body = file.read()
                with open(os.path.join(SAMPLES, name + ".md"), encoding="utf-8") as file:
                    expected = file.read()
                base_url = CLOUD if name.startswith("cloud") else DATACENTER
                self.assertEqual(to_markdown(body, base_url, heading_offset=1) + "\n", expected)


class TextTests(unittest.TestCase):
    def test_headings_move_down_by_the_offset_up_to_level_six(self):
        self.assertEqual(convert("<h1>A</h1><h5>B</h5><h6><strong>C</strong></h6><h2> </h2>", heading_offset=1),
                         "## A\n\n###### B\n\n###### C")

    def test_emphasis_keeps_its_spaces_outside(self):
        self.assertEqual(convert("<p>A room is <strong>booked </strong>for<em> a slot</em>.</p>"),
                         "A room is **booked** for *a slot*.")
        self.assertEqual(convert("<p><b><strong>Once</strong></b> <em></em><del>old</del></p>"), "**Once** ~~old~~")

    def test_text_is_escaped_where_markdown_would_read_it(self):
        self.assertEqual(convert("<p>a*b [c] `d` snake_case _lead trail_ &lt;tag&gt; &amp;amp;</p>"),
                         "a\\*b \\[c\\] \\`d\\` snake_case \\_lead trail\\_ \\<tag> &amp;amp;")
        for line, expected in (("# not a heading", "\\# not a heading"), ("> not a quote", "\\> not a quote"),
                               ("- not an item", "\\- not an item"), ("+ not an item", "\\+ not an item"),
                               ("1. not an item", "1\\. not an item"), ("3) not an item", "3\\) not an item"),
                               ("---", "\\---"), ("===", "\\==="), ("#tag", "#tag"), ("2027-01-04", "2027-01-04")):
            with self.subTest(line=line):
                self.assertEqual(convert(f"<p>{line}</p>"), expected)

    def test_white_space_collapses_and_line_breaks_stay(self):
        self.assertEqual(convert("<p>  one\n  two&nbsp;&nbsp;three<br/>four&#8203;</p><p>&nbsp;</p>"),
                         "one two three\nfour")

    def test_scripts_styles_and_navigation_are_dropped(self):
        body = ("<script>alert(1)</script><style>p {}</style><nav>Menu</nav>"
                '<div class="toc-macro"><a href="#a">A</a></div><p>Kept<span class="confluence-anchor-link" id="x"></span></p>')
        self.assertEqual(convert(body), "Kept")

    def test_broken_markup_keeps_its_text(self):
        self.assertEqual(convert("<p>One <strong>two</p><p>three</em> four"), "One **two**\n\nthree four")
        self.assertEqual(convert(""), "")


class LinkTests(unittest.TestCase):
    def test_relative_links_resolve_against_the_base_url(self):
        self.assertEqual(convert('<a href="/wiki/spaces/ROOMS/pages/101/Specs">Specs</a>'),
                         "[Specs](https://example.atlassian.net/wiki/spaces/ROOMS/pages/101/Specs)")
        self.assertEqual(convert('<a href="/confluence/display/ROOMS/API">API</a>', DATACENTER),
                         "[API](https://wiki.example.net/confluence/display/ROOMS/API)")

    def test_anchors_and_scripts_keep_only_their_text(self):
        self.assertEqual(convert('<a href="#Rules">Rules</a> <a href="javascript:void(0)">Run</a>'), "Rules Run")

    def test_link_targets_and_bare_links(self):
        self.assertEqual(convert('<a href="https://rooms.example.net/a b(c)">Doc</a>'),
                         "[Doc](https://rooms.example.net/a%20b%28c%29)")
        self.assertEqual(convert('<a href="https://rooms.example.net/help"></a>'), "<https://rooms.example.net/help>")

    def test_mentions_are_names(self):
        self.assertEqual(convert('<a class="confluence-userlink user-mention" href="/display/~alice">Alice Martin</a>'),
                         "@Alice Martin")

    def test_images_keep_their_text_and_link(self):
        self.assertEqual(convert('<img src="/wiki/download/attachments/102/plan%20A.png?version=1"/>'),
                         "![plan A.png](https://example.atlassian.net/wiki/download/attachments/102/plan%20A.png?version=1)")
        self.assertEqual(convert('<img class="icon" src="/i.png"/><img alt="Map" src="data:image/png;base64,AA"/>'), "Map")

    def test_emoticons(self):
        self.assertEqual(convert('<img class="emoticon emoticon-warning" data-emoticon-name="warning" alt="(warning)"/>'),
                         "⚠️")
        self.assertEqual(convert('<img class="emoticon" data-emoji-id="1f680" data-emoji-fallback="🚀"/>'), "🚀")
        self.assertEqual(convert('<ac:emoticon ac:name="unknown-face"/>'), "")


class CodeTests(unittest.TestCase):
    def test_a_code_block_keeps_its_text_and_language(self):
        body = ('<pre class="syntaxhighlighter-pre" data-syntaxhighlighter-params="brush: py; gutter: false">'
                'if a &lt; b:\n    print("```")</pre>')
        self.assertEqual(convert(body), '````python\nif a < b:\n    print("```")\n````')
        self.assertEqual(convert('<pre><code class="language-go">x := 1</code></pre>'), "```go\nx := 1\n```")

    def test_inline_code_holds_backticks(self):
        self.assertEqual(convert("<p><code>a`b</code> and <code>`c</code></p>"), "``a`b`` and `` `c ``")

    def test_storage_code_keeps_its_cdata_verbatim(self):
        body = ('<ac:structured-macro ac:name="code"><ac:parameter ac:name="language">xml</ac:parameter>'
                '<ac:plain-text-body><![CDATA[<room id="1">&amp;</room>]]></ac:plain-text-body></ac:structured-macro>')
        self.assertEqual(convert(body), '```xml\n<room id="1">&amp;</room>\n```')


class ListTests(unittest.TestCase):
    def test_nested_lists_indent_under_their_item(self):
        body = '<ol start="4"><li>Four<ul><li>a</li><li><p>b</p><pre>x</pre></li></ul></li><li>Five</li></ol>'
        self.assertEqual(convert(body), "4. Four\n   - a\n   - b\n\n     ```\n     x\n     ```\n5. Five")

    def test_a_list_directly_inside_a_list_joins_the_previous_item(self):
        self.assertEqual(convert("<ul><li>a</li><ul><li>b</li></ul></ul>"), "- a\n  - b")

    def test_tasks_of_both_formats(self):
        self.assertEqual(convert('<ul class="inline-task-list"><li class="checked">Done</li><li>Open</li></ul>'),
                         "- [x] Done\n- [ ] Open")
        body = ("<ac:task-list><ac:task><ac:task-id>1</ac:task-id><ac:task-status>complete</ac:task-status>"
                "<ac:task-body>Done</ac:task-body></ac:task></ac:task-list>")
        self.assertEqual(convert(body), "- [x] Done")

    def test_consecutive_lists_stay_apart(self):
        self.assertEqual(convert("<ul><li>a</li></ul><ul><li>b</li></ul><ol><li>c</li></ol>"),
                         "- a\n\n<!-- -->\n\n- b\n\n1. c")


class TableTests(unittest.TestCase):
    def test_cells_are_flattened_and_escaped(self):
        body = ("<table><tr><td>Name</td><td>Value</td></tr>"
                "<tr><td>a|b</td><td><p>one</p><ul><li>two</li></ul><pre>x\ny</pre></td></tr>"
                '<tr><td colspan="2">wide</td></tr></table>')
        self.assertEqual(convert(body), "| Name | Value |\n| --- | --- |\n| a\\|b | one<br>- two<br>`x y` |\n| wide |  |")

    def test_a_nested_table_becomes_one_line(self):
        body = "<table><tr><th>Outer</th></tr><tr><td><table><tr><td>a</td><td>b</td></tr><tr><td>c</td></tr></table></td></tr></table>"
        self.assertEqual(convert(body), "| Outer |\n| --- |\n| a, b; c |")

    def test_an_empty_table_is_dropped(self):
        self.assertEqual(convert("<table><tr><td> </td></tr></table>"), "")


class MacroTests(unittest.TestCase):
    def test_storage_panels_are_quotes(self):
        for name, label in (("info", "Info"), ("note", "Note"), ("warning", "Warning"), ("tip", "Tip")):
            body = (f'<ac:structured-macro ac:name="{name}"><ac:parameter ac:name="title">Read me</ac:parameter>'
                    "<ac:rich-text-body><p>Text</p></ac:rich-text-body></ac:structured-macro>")
            with self.subTest(name=name):
                self.assertEqual(convert(body), f"> **{label}: Read me**\n>\n> Text")

    def test_storage_inline_macros(self):
        body = ('<p><ac:structured-macro ac:name="status"><ac:parameter ac:name="title">Draft</ac:parameter>'
                '</ac:structured-macro> <ac:structured-macro ac:name="jira"><ac:parameter ac:name="jqlQuery">'
                "project = ROOM</ac:parameter></ac:structured-macro></p>")
        self.assertEqual(convert(body), "[Draft] Jira issues `project = ROOM`")

    def test_unknown_storage_macros_keep_their_body(self):
        rich = '<ac:structured-macro ac:name="details"><ac:rich-text-body><p>Owner: facilities</p></ac:rich-text-body></ac:structured-macro>'
        plain = '<ac:structured-macro ac:name="sql"><ac:plain-text-body><![CDATA[SELECT 1]]></ac:plain-text-body></ac:structured-macro>'
        empty = '<ac:structured-macro ac:name="children"/>'
        self.assertEqual(convert(rich + plain + empty), "Owner: facilities\n\n```\nSELECT 1\n```")

    def test_storage_links_and_images(self):
        body = ('<p><ac:link><ri:page ri:content-title="Booking rules"/></ac:link>, '
                '<ac:link><ri:url ri:value="https://rooms.example.net"/><ac:link-body><em>site</em></ac:link-body></ac:link>, '
                '<ac:image><ri:url ri:value="https://rooms.example.net/plan.png"/></ac:image>, '
                '<ac:image><ri:attachment ri:filename="map.png"/></ac:image></p>')
        self.assertEqual(convert(body), "Booking rules, [*site*](https://rooms.example.net), "
                                        "![plan.png](https://rooms.example.net/plan.png), [image: map.png]")


class EscapeTests(unittest.TestCase):
    def test_escape(self):
        self.assertEqual(escape("API [v2] *beta* my_var _x"), "API \\[v2\\] \\*beta\\* my_var \\_x")


if __name__ == "__main__":
    unittest.main()
