# The Federation Page (F) lists this daemon's spoke federations. The smoke daemon is unfederated, so the Page says
# "No spoke federations"; esc returns to the Page shown before.
ctl key F
expect_tree "[data-id='main.columns.list.empty']" '.ok and .count == 1 and (.nodes[0] | tojson | contains("No spoke federations"))'
ctl key escape
expect_tree "[data-id='main.columns.list.issues']" '.count == 1'
