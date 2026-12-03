# Dashboard UI components

The dashboard uses the Zaidan registry configured in [components.json](../../../../components.json). These local components use the registry's conventions and the matching rules in [base.css](../../styles/base.css).

| Local component | Built on | Used by |
| --- | --- | --- |
| [popover.tsx](popover.tsx) | `@kobalte/core/popover` | [Feed filters](../../feed/FeedFilters.tsx) |
| [toggle-group.tsx](toggle-group.tsx) | `@kobalte/core/toggle-group` | [Feed view switch](../../feed/FeedPanel.tsx) |

Keep feature-specific compositions in the screens that use them. For example, the feed filter combines the popover, search input, and checkbox list in [FeedFilters.tsx](../../feed/FeedFilters.tsx).
