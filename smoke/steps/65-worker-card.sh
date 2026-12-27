# W on the Jobs Page opens the Worker card. With no worker.toml it offers Set up: the trust choice and a save write a worker.toml,
# and the card says the plugin starts the worker. Run it with throwaway XDG_CONFIG_HOME and XDG_STATE_HOME: it writes the worker
# config there and removes it again.
: "${XDG_CONFIG_HOME:?run this step with a throwaway XDG_CONFIG_HOME}" "${XDG_STATE_HOME:?run this step with a throwaway XDG_STATE_HOME}"
wc_file="$XDG_CONFIG_HOME/tern-kata/worker.toml"
[[ ! -e "$wc_file" ]]

ctl key 2
expect_tree "[data-id='main.columns.list.jobs']" '.ok and .count == 1'
expect_tree "[data-id='main.columns.list.worker']" '.ok and .count == 1 and (.nodes[0] | [.. | objects | .text? // empty] | join(" ") | contains("none set up for smoke"))'
ctl key W
expect_tree "[data-id='layer.worker.trust.control']" '.count == 1'
ctl click "[data-id='layer.worker.trust.control']"
ctl key Ctrl+o
expect_tree "[data-id='layer.worker.saved']" '.ok and .count == 1 and (.nodes[0].text | contains("worker.toml written"))'
expect_tree "[data-id='layer.worker.next']" '.ok and .count == 1 and (.nodes[0].text | contains("starts the worker within"))'
[[ -s "$wc_file" ]]
grep -q 'name = "smoke"' "$wc_file"
ctl key Escape
expect_tree "[data-id='layer.worker']" '.ok and .count == 0'

rm -f "$wc_file"
ctl key 1
