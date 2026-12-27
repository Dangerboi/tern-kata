ctl key enter
expect_tree "[data-id^='main.columns.detail.viewport.content.body']" '.ok and .count == 1 and ([.nodes[] | .. | objects | .text? // empty] | join(" ") | contains("seeded body"))'
# Every value of the left column starts at the same x, in the sans face as in mono.
expect_tree "[data-id^='main.columns.detail.viewport.content.properties.facts.left.'][data-id\$='.v']" '.ok and .count >= 1 and ([.nodes[].rect[0]] | unique | length == 1)'
ctl key escape
