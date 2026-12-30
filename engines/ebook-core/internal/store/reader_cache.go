package store

import (
	"container/list"
	"sync"

	"ariadne/ebook-core/internal/model"
)

type readerCacheKey struct {
	bookID int64
	format string
	sha256 string
}

type readerCacheItem struct {
	key  readerCacheKey
	book model.Book
}

// readerCache 是最近 N 本书已解析 OEBBook 的线程安全 LRU。
// 失效条件：key 包含 book_id + format + sha256；文件或元数据更新导致 sha 变化时自然未命中。
type readerCache struct {
	mu       sync.Mutex
	capacity int
	order    *list.List
	items    map[readerCacheKey]*list.Element
}

func newReaderCache(capacity int) *readerCache {
	if capacity < 1 {
		capacity = 8
	}
	return &readerCache{
		capacity: capacity,
		order:    list.New(),
		items:    make(map[readerCacheKey]*list.Element),
	}
}

func (c *readerCache) get(key readerCacheKey) (model.Book, bool) {
	if c == nil {
		return model.Book{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	elem, ok := c.items[key]
	if !ok {
		return model.Book{}, false
	}
	c.order.MoveToFront(elem)
	return elem.Value.(*readerCacheItem).book, true
}

func (c *readerCache) put(key readerCacheKey, book model.Book) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.items[key]; ok {
		elem.Value.(*readerCacheItem).book = book
		c.order.MoveToFront(elem)
		return
	}
	elem := c.order.PushFront(&readerCacheItem{key: key, book: book})
	c.items[key] = elem
	for c.order.Len() > c.capacity {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		c.order.Remove(oldest)
		delete(c.items, oldest.Value.(*readerCacheItem).key)
	}
}

func (c *readerCache) len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len()
}

// invalidateBook 主动移除某本书的全部缓存（删除/重建等场景可选调用）。
func (c *readerCache) invalidateBook(bookID int64) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, elem := range c.items {
		if key.bookID == bookID {
			c.order.Remove(elem)
			delete(c.items, key)
		}
	}
}
