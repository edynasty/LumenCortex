// The window followed the drag at 560 too.
const [, drag] = __NATIVE__;
return { moved: drag.moved, activeBefore: drag.activeBefore, pass: drag.activeBefore && Math.abs(drag.moved.dx + 120) <= 2 && Math.abs(drag.moved.dy - 60) <= 2 };
