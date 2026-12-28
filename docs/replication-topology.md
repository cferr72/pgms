# Replication Topology

Connect the servers you want to monitor in Object Explorer, then open **Tools → Replication Topology**. Choose the registered sessions with Space, or press A to monitor all open registrations, and Enter to collect. F5 refreshes the registration inventory and takes another sample. In all-session mode new open registrations are included automatically. In subset mode use S to include additional registrations; Enter there while a sample is being taken cancels it and starts over with the new choice. The dashboard borrows the application connections and performs read-only collection.

## Graph views and controls

| Key | Action |
|---|---|
| O | Overview of physical groups and logical links between them |
| P | Physical replication, including independent groups and cascading standbys |
| L | Logical replication relationships |
| F | Focus on the selected server and its immediate neighbors |
| H | Switch Physical orientation |
| A | Choose Physical orientation automatically |
| Tab / Shift+Tab | Select the next / previous server |
| D | Toggle selected details in the graph |
| Arrow keys, Page Up / Down, Home / End | Scroll the graph |
| Ctrl+Left / Right | Scroll horizontally |
| Mouse wheel / scrollbar | Scroll the graph or detail area |
| Ctrl+Up / Down | Scroll selected details |
| M, [ / ] | Maximize graph or adjust detail pane |
| V | Cycle through the graph, observation ledger and diagnostics |
| W / E | View warning / error findings |
| / | Filter observations and the graph as you type; Enter or a click elsewhere applies, Esc cancels |
| S | Choose registered connections |
| F5 | Refresh |
| Ctrl+W | Close the dashboard |

## Interpreting observations

The dashboard samples the role, WAL senders and receivers, slots, logical subscriptions and subscription workers from the selected connections. A standby's subscriptions are left out: they are its primary's, and it applies none of them. Graph edges are inferred from matching reported route or slot evidence. Dashed links denote inferred relationships. A route matches only between connections made through the same SSH bastion, or both direct, as one address behind two bastions can be two servers; a match across them is listed as a candidate. An unresolved observation has no reliably matched registered peer. A stale relationship is historical evidence from an earlier sample, with a separate timestamp. Up to 4,096 stale records are retained, newest first when the limit is reached. Current observations remain available in full.

The registration summary counts open connection objects and successfully observed nodes separately. A registration can remain open while database queries fail. Cards and details report monitoring availability, including restricted and partial samples. Replication health depends on PostgreSQL's operational state and must be investigated using the reported evidence. An observed sender or receiver alone does not establish end-to-end health or replay progress.

The observation ledger preserves route and slot evidence, including ambiguous matches. Info findings describe unresolved identity or historical information. Warning findings cover enabled subscriptions with no observed apply worker when worker statistics were available. Error findings describe collection failures. When detailed routing reaches its computational budget, the graph displays SIMPLIFIED [V ledger]. Simplified routing uses fewer candidate paths, permits shared tracks and omits inline relationship badges. The observation ledger retains every relationship with its original direction and evidence. The graph reports the count of ledger-only relationships when no safe path can be drawn; press V to inspect them.

The implementation supports the PostgreSQL versions supported by pgMS (15 and later). The laboratory uses PostgreSQL 18 and Patroni on PostgreSQL 17. The existing replication API integration matrix covers 15–18. Queries are scoped to the monitoring role's privileges. No discovered endpoint is connected automatically.

pgMS is an interactive DBA tool. The intended optimization range is 2–50 registered servers, with extended scalability coverage through 250. Larger inventories are outside the performance optimization scope. Registration remains unrestricted.

Layout engineering targets are 100 ms through 20 nodes, 500 ms through 50 nodes, 1 second through 100 nodes and 2 seconds through 250 nodes. Pathological synthetic graphs may exceed these targets if routing work is bounded and navigation remains responsive. The graph is scrollable, with independently scrollable evidence details.
