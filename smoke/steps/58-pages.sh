# The Page bar in the top bar draws its seven Pages, and a click on one switches to it.
expect_tree "[data-id^='main.topbar.left.pages.'][data-id$='.label']" '.ok and .count == 7 and (.nodes[0].text | contains("Issues")) and (.nodes[1].text | contains("Jobs")) and (.nodes[2].text | contains("Runs")) and (.nodes[3].text | contains("Workflows")) and (.nodes[4].text | contains("Board")) and (.nodes[5].text | contains("Attention")) and (.nodes[6].text | contains("Crunch"))'
expect_tree "[data-id='main.columns.list.issues']" '.count == 1'
ctl click "[data-id='main.topbar.left.pages.board']"
expect_tree "[data-id='main.columns.list.board']" '.count == 1'
ctl click "[data-id='main.topbar.left.pages.issues']"
expect_tree "[data-id='main.columns.list.issues']" '.count == 1'
