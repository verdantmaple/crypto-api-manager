package hyperliquid

import (
	"encoding/binary"
	"math"
)

type msgpackWriter struct {
	buf []byte
}

func newMsgpackWriter() *msgpackWriter {
	return &msgpackWriter{buf: make([]byte, 0, 256)}
}

func (w *msgpackWriter) bytes() []byte {
	return w.buf
}

func (w *msgpackWriter) writeNil() {
	w.buf = append(w.buf, 0xc0)
}

func (w *msgpackWriter) writeBool(v bool) {
	if v {
		w.buf = append(w.buf, 0xc3)
	} else {
		w.buf = append(w.buf, 0xc2)
	}
}

func (w *msgpackWriter) writeInt(v int64) {
	if v >= 0 {
		w.writeUint(uint64(v))
		return
	}

	if v >= -32 {
		w.buf = append(w.buf, byte(v))
		return
	}

	if v >= math.MinInt8 {
		w.buf = append(w.buf, 0xd0, byte(int8(v)))
		return
	}

	if v >= math.MinInt16 {
		b := make([]byte, 2)
		binary.BigEndian.PutUint16(b, uint16(int16(v)))
		w.buf = append(w.buf, 0xd1)
		w.buf = append(w.buf, b...)
		return
	}

	if v >= math.MinInt32 {
		b := make([]byte, 4)
		binary.BigEndian.PutUint32(b, uint32(int32(v)))
		w.buf = append(w.buf, 0xd2)
		w.buf = append(w.buf, b...)
		return
	}

	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, uint64(v))
	w.buf = append(w.buf, 0xd3)
	w.buf = append(w.buf, b...)
}

func (w *msgpackWriter) writeUint(v uint64) {

	if v <= 127 {
		w.buf = append(w.buf, byte(v))
		return
	}

	if v <= math.MaxUint8 {
		w.buf = append(w.buf, 0xcc, byte(v))
		return
	}

	if v <= math.MaxUint16 {
		b := make([]byte, 2)
		binary.BigEndian.PutUint16(b, uint16(v))
		w.buf = append(w.buf, 0xcd)
		w.buf = append(w.buf, b...)
		return
	}

	if v <= math.MaxUint32 {
		b := make([]byte, 4)
		binary.BigEndian.PutUint32(b, uint32(v))
		w.buf = append(w.buf, 0xce)
		w.buf = append(w.buf, b...)
		return
	}

	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, v)
	w.buf = append(w.buf, 0xcf)
	w.buf = append(w.buf, b...)
}

func (w *msgpackWriter) writeString(s string) {
	l := len(s)
	if l <= 31 {

		w.buf = append(w.buf, byte(0xa0|l))
	} else if l <= math.MaxUint8 {

		w.buf = append(w.buf, 0xd9, byte(l))
	} else if l <= math.MaxUint16 {

		b := make([]byte, 2)
		binary.BigEndian.PutUint16(b, uint16(l))
		w.buf = append(w.buf, 0xda)
		w.buf = append(w.buf, b...)
	} else {

		b := make([]byte, 4)
		binary.BigEndian.PutUint32(b, uint32(l))
		w.buf = append(w.buf, 0xdb)
		w.buf = append(w.buf, b...)
	}
	w.buf = append(w.buf, []byte(s)...)
}

func (w *msgpackWriter) writeMapHeader(n int) {
	if n <= 15 {

		w.buf = append(w.buf, byte(0x80|n))
	} else if n <= math.MaxUint16 {

		b := make([]byte, 2)
		binary.BigEndian.PutUint16(b, uint16(n))
		w.buf = append(w.buf, 0xde)
		w.buf = append(w.buf, b...)
	} else {

		b := make([]byte, 4)
		binary.BigEndian.PutUint32(b, uint32(n))
		w.buf = append(w.buf, 0xdf)
		w.buf = append(w.buf, b...)
	}
}

func (w *msgpackWriter) writeArrayHeader(n int) {
	if n <= 15 {

		w.buf = append(w.buf, byte(0x90|n))
	} else if n <= math.MaxUint16 {

		b := make([]byte, 2)
		binary.BigEndian.PutUint16(b, uint16(n))
		w.buf = append(w.buf, 0xdc)
		w.buf = append(w.buf, b...)
	} else {

		b := make([]byte, 4)
		binary.BigEndian.PutUint32(b, uint32(n))
		w.buf = append(w.buf, 0xdd)
		w.buf = append(w.buf, b...)
	}
}

type orderWire struct {
	Asset      int
	IsBuy      bool
	LimitPx    string
	Sz         string
	ReduceOnly bool
	OrderType  orderTypeWire
	Cloid      *string
}

type orderTypeWire struct {
	Limit   *limitOrderType
	Trigger *triggerOrderType
}

type limitOrderType struct {
	Tif string
}

type triggerOrderType struct {
	IsMarket  bool
	TriggerPx string
	TpSl      string
}

type cancelWire struct {
	Asset   int
	OrderID int64
}

func encodeOrderAction(orders []orderWire, grouping string) []byte {
	w := newMsgpackWriter()

	w.writeMapHeader(3)

	w.writeString("type")
	w.writeString("order")

	w.writeString("orders")
	w.writeArrayHeader(len(orders))
	for i := range orders {
		encodeOrderWire(w, &orders[i])
	}

	w.writeString("grouping")
	w.writeString(grouping)

	return w.bytes()
}

func encodeOrderWire(w *msgpackWriter, order *orderWire) {
	fields := 6
	if order.Cloid != nil {
		fields = 7
	}
	w.writeMapHeader(fields)

	w.writeString("a")
	w.writeInt(int64(order.Asset))

	w.writeString("b")
	w.writeBool(order.IsBuy)

	w.writeString("p")
	w.writeString(order.LimitPx)

	w.writeString("s")
	w.writeString(order.Sz)

	w.writeString("r")
	w.writeBool(order.ReduceOnly)

	w.writeString("t")
	encodeOrderTypeWire(w, &order.OrderType)

	if order.Cloid != nil {
		w.writeString("c")
		w.writeString(*order.Cloid)
	}
}

func encodeOrderTypeWire(w *msgpackWriter, ot *orderTypeWire) {
	if ot.Limit != nil {

		w.writeMapHeader(1)
		w.writeString("limit")
		w.writeMapHeader(1)
		w.writeString("tif")
		w.writeString(ot.Limit.Tif)
	} else if ot.Trigger != nil {

		w.writeMapHeader(1)
		w.writeString("trigger")
		w.writeMapHeader(3)
		w.writeString("isMarket")
		w.writeBool(ot.Trigger.IsMarket)
		w.writeString("triggerPx")
		w.writeString(ot.Trigger.TriggerPx)
		w.writeString("tpsl")
		w.writeString(ot.Trigger.TpSl)
	}
}

func encodeCancelAction(cancels []cancelWire) []byte {
	w := newMsgpackWriter()

	w.writeMapHeader(2)

	w.writeString("type")
	w.writeString("cancel")

	w.writeString("cancels")
	w.writeArrayHeader(len(cancels))
	for _, c := range cancels {
		w.writeMapHeader(2)
		w.writeString("a")
		w.writeInt(int64(c.Asset))
		w.writeString("o")
		w.writeInt(c.OrderID)
	}

	return w.bytes()
}
