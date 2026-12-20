import 'dart:math' as math;

import 'package:flutter/gestures.dart' show PointerDeviceKind;
import 'package:flutter/material.dart';

import '../../theme.dart';
import '../widgets.dart';

/// 键盘或横屏压缩高度时，筛选区可独立滚动，列表保留可用高度。
class TablePane extends StatelessWidget {
  const TablePane({
    super.key,
    required this.controls,
    required this.table,
    required this.footer,
  });

  final List<Widget> controls;
  final Widget table;
  final Widget footer;

  @override
  Widget build(BuildContext context) {
    return LayoutBuilder(
      builder: (context, constraints) {
        final height = constraints.maxHeight;
        return Column(
          children: [
            ConstrainedBox(
              constraints: BoxConstraints(
                maxHeight: height * (height < 300 ? 0.36 : 0.55),
              ),
              child: SingleChildScrollView(
                primary: false,
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: controls,
                ),
              ),
            ),
            Expanded(child: table),
            if (height >= 200) footer,
          ],
        );
      },
    );
  }
}

/// 宽屏表头和数据行共用横向滚动位置，窄屏保留相同的排序字段。
class AdaptiveTable<T extends Object> extends StatelessWidget {
  const AdaptiveTable({
    super.key,
    required this.width,
    required this.header,
    required this.sort,
    required this.ascending,
    required this.columns,
    required this.onSort,
    required this.count,
    required this.empty,
    required this.rowHeight,
    required this.row,
  });

  final double width;
  final Widget header;
  final T sort;
  final bool ascending;
  final List<(T, String)> columns;
  final ValueChanged<T> onSort;
  final int count;
  final Widget empty;
  final double rowHeight;
  final Widget Function(int index, bool compact) row;

  @override
  Widget build(BuildContext context) {
    final behavior = ScrollConfiguration.of(context);
    final p = HaloPalette.of(context);
    return LayoutBuilder(
      builder: (context, constraints) {
        final compact = constraints.maxWidth < HaloMetrics.listBreakpoint;
        final table = Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            ColoredBox(
              color: p.cardHover,
              child: compact
                  ? Padding(
                      padding: const EdgeInsets.symmetric(
                        horizontal: HaloMetrics.compactPadding,
                        vertical: HaloMetrics.lineGap,
                      ),
                      child: Row(
                        children: [
                          Icon(Icons.sort, size: 16, color: p.textSecondary),
                          const SizedBox(width: HaloMetrics.rowGap),
                          Text(
                            '排序',
                            style: Theme.of(context).textTheme.bodySmall,
                          ),
                          const Spacer(),
                          Flexible(
                            flex: 4,
                            child: HaloDropdown<T>(
                              width: 132,
                              items: columns,
                              value: sort,
                              onChanged: (key) {
                                if (key != null && key != sort) onSort(key);
                              },
                            ),
                          ),
                          IconButton(
                            tooltip: '切换排序方向',
                            onPressed: () => onSort(sort),
                            icon: Icon(
                              ascending
                                  ? Icons.arrow_upward
                                  : Icons.arrow_downward,
                            ),
                          ),
                        ],
                      ),
                    )
                  : Align(alignment: Alignment.centerLeft, child: header),
            ),
            const Divider(),
            Expanded(
              child: count == 0
                  ? empty
                  : ScrollConfiguration(
                      behavior: behavior,
                      child: ListView.builder(
                        key: ValueKey(compact),
                        itemCount: count,
                        itemExtent: compact ? null : rowHeight,
                        itemBuilder: (_, i) => row(i, compact),
                      ),
                    ),
            ),
          ],
        );
        if (compact) return table;
        return ScrollConfiguration(
          behavior: behavior.copyWith(
            dragDevices: haloTouchPlatform(context)
                ? const {PointerDeviceKind.touch, PointerDeviceKind.stylus}
                : const {},
          ),
          child: SingleChildScrollView(
            scrollDirection: Axis.horizontal,
            child: SizedBox(
              width: math.max(width, constraints.maxWidth),
              child: table,
            ),
          ),
        );
      },
    );
  }
}

/// 纵向条目在点击完成后选择，滑动列表时不更改选中状态。
class CompactTableRow extends StatelessWidget {
  const CompactTableRow({
    super.key,
    required this.selected,
    required this.onSelect,
    required this.onMenu,
    required this.child,
    this.onDetails,
  });

  final bool selected;
  final VoidCallback onSelect;
  final VoidCallback? onDetails;
  final ValueChanged<Offset> onMenu;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final p = HaloPalette.of(context);
    return Semantics(
      selected: selected,
      child: GestureDetector(
        onSecondaryTapUp: (event) => onMenu(event.globalPosition),
        onLongPressStart: (event) => onMenu(event.globalPosition),
        child: Ink(
          decoration: BoxDecoration(
            color: selected ? p.accentSubtle : p.card,
            border: Border(bottom: BorderSide(color: p.border)),
          ),
          child: InkWell(
            onTap: onSelect,
            onDoubleTap: onDetails,
            child: Padding(
              padding: const EdgeInsets.symmetric(
                horizontal: HaloMetrics.compactPadding,
                vertical: HaloMetrics.blockGap,
              ),
              child: child,
            ),
          ),
        ),
      ),
    );
  }
}
