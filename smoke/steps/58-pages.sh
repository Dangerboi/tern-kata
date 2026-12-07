# The Page bar in the top bar switches between the Issues and Board Pages by key and by click; the Board Page opens the Column view
# on Enter and Esc comes back to the Board, as Board mode did.
expect_tree "[data-id^='main.topbar.left.pages.'][data-id$='.label']" '.ok and .count == 6 and (.nodes[0].text | contains("Issues")) and (.nodes[1].text | contains("Jobs")) and (.nodes[2].text | contains("Runs")) and (.nodes[3].text | contains("Workflows")) and (.nodes[4].text | contains("Board")) and (.nodes[5].text | contains("Attention"))'
expect_tree "[data-id='main.columns.list.issues']" '.count == 1'
ctl key 5
expect_tree "[data-id='main.columns.list.board']" '.count == 1'
expect_tree "[data-id='main.columns.list.issues']" '.count == 0'
ctl key 1
expect_tree "[data-id='main.columns.list.issues']" '.count == 1'
expect_tree "[data-id='main.columns.list.board']" '.count == 0'
ctl click "[data-id='main.topbar.left.pages.board']"
expect_tree "[data-id='main.columns.list.board']" '.count == 1'
ctl key enter
expect_tree "[data-id='main.columns.list.lane']" '.count == 1'
ctl key escape
expect_tree "[data-id='main.columns.list.board']" '.count == 1'
ctl click "[data-id='main.topbar.left.pages.issues']"
expect_tree "[data-id='main.columns.list.issues']" '.count == 1'
ctl key b
expect_tree "[data-id='main.columns.list.board']" '.count == 1'
ctl key b
expect_tree "[data-id='main.columns.list.issues']" '.count == 1'
# C opens the Credentials Page, a Lettered Page: the Page bar draws it only while it is shown, it takes the Board's place, and esc
# (then backspace) comes back to the Page shown before.
ctl key 5
expect_tree "[data-id='main.columns.list.board']" '.count == 1'
ctl key C
expect_tree "[data-id^='main.topbar.left.pages.'][data-id$='.label']" '.ok and .count == 7 and (.nodes[6].text | contains("Credentials"))'
expect_tree "[data-id='main.columns.list.board']" '.count == 0'
ctl key escape
expect_tree "[data-id='main.columns.list.board']" '.count == 1'
expect_tree "[data-id^='main.topbar.left.pages.'][data-id$='.label']" '.ok and .count == 6'
ctl key C
expect_tree "[data-id^='main.topbar.left.pages.'][data-id$='.label']" '.ok and .count == 7'
ctl key backspace
expect_tree "[data-id='main.columns.list.board']" '.count == 1'
ctl key 1
expect_tree "[data-id='main.columns.list.issues']" '.count == 1'
# Every list Page opens with its own head: the Page's name in the title, then a muted count and scope.
for page_key in 2:Jobs 3:Runs 4:Workflows 6:Attention; do
  ctl key "${page_key%%:*}"
  expect_tree "[data-id^='main.columns.list'][data-id\$='.heading.title']" ".ok and .count == 1 and .nodes[0].text == \"${page_key#*:}\""
done
ctl key 1
expect_tree "[data-id='main.columns.list.issues']" '.count == 1'
